package store

import (
	"context"
	"database/sql"
	"time"

	"netpatrol/internal/monitor"
)

// Older databases have state transitions but no per-round continuity markers.
// Only join transitions when their previous state and configuration agree.
func importPatrolHistory(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `WITH events AS (
 SELECT device_id,version,area_id,at_ns,json_extract(event,'$.current') AS state,
 lead(at_ns) OVER w AS next_at,lead(json_extract(event,'$.previous')) OVER w AS prior,
 lead(json_extract(event,'$.current')) OVER w AS next_state,
 lead(version) OVER w AS next_version,lead(area_id) OVER w AS next_area
 FROM state_events WINDOW w AS (PARTITION BY device_id ORDER BY at_ns,id)
 ), intervals AS (
 SELECT e.*,CASE WHEN next_version=e.version AND next_area=e.area_id AND prior=e.state THEN next_at
 WHEN next_at IS NULL AND r.version=e.version AND r.state=e.state AND r.state_since_ns=e.at_ns
 THEN max(e.at_ns,r.completed_ns) ELSE e.at_ns END AS finish
 FROM events e LEFT JOIN latest_results r ON r.device_id=e.device_id
 )
 INSERT OR IGNORE INTO patrol_spans(device_id,start_ns,last_ns,end_ns,version,area_id,state,ending)
 SELECT device_id,at_ns,finish,finish,version,area_id,state,
 CASE WHEN finish=next_at AND next_state IN ('healthy','partial','down') THEN next_state ELSE 'gap' END FROM intervals`)
	return err
}

func recordPatrolSpan(ctx context.Context, tx *sql.Tx, obs Observation, area int64, snap monitor.Snapshot, settings monitor.Settings) error {
	at := obs.Round.CompletedAt.UnixNano()
	// A late or missed round must not extend evidence over a monitoring outage.
	deadline := obs.Round.CompletedAt.Add(snap.Interval + max(settings.PingTimeout, settings.TCPTimeout) + time.Second).UnixNano()
	_, err := tx.ExecContext(ctx, `UPDATE patrol_spans SET
 end_ns=CASE WHEN end_ns>=? AND version=? AND area_id=? THEN ? ELSE last_ns END,
 ending=CASE WHEN end_ns>=? AND version=? AND area_id=? AND ?<>'unknown' THEN ? ELSE 'gap' END
 WHERE device_id=? AND ending='open' AND (state<>? OR end_ns<? OR version<>? OR area_id<>?)`,
		at, obs.Version, area, at, at, obs.Version, area, snap.State, snap.State, obs.DeviceID, snap.State, at, obs.Version, area)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO patrol_spans(device_id,start_ns,last_ns,end_ns,version,area_id,state)
 VALUES(?,?,?,?,?,?,?) ON CONFLICT(device_id) WHERE ending='open' DO UPDATE SET last_ns=excluded.last_ns,end_ns=excluded.end_ns`,
		obs.DeviceID, at, at, deadline, obs.Version, area, snap.State)
	return err
}

func (s *Store) ActiveDeviceTrace(ctx context.Context, id int64) (string, error) {
	var reason string
	err := s.reader.QueryRowContext(ctx, `SELECT coalesce((SELECT reason FROM device_trace_queue WHERE device_id=? AND active=1),'')`, id).Scan(&reason)
	return reason, err
}

func traceReason(round monitor.Round) string {
	tcp := round.TCP.Outcome
	lost := !round.EchoSentAt.IsZero() && (round.Ping.Outcome == monitor.Timeout || round.Ping.Outcome == monitor.Unreachable)
	unavailable := tcp == monitor.Timeout || tcp == monitor.Refused || tcp == monitor.Unreachable
	switch {
	case unavailable && lost:
		return "TCP 不可用、Ping 丢包"
	case unavailable:
		return "TCP 不可用"
	case lost:
		return "Ping 丢包"
	}
	return ""
}

func updateTraceQueue(ctx context.Context, tx *sql.Tx, obs Observation, previous monitor.Round) error {
	reason := traceReason(obs.Round)
	if reason == traceReason(previous) {
		return nil
	}
	if reason == "" {
		_, err := tx.ExecContext(ctx, "UPDATE device_trace_queue SET active=0 WHERE device_id=? AND version=?", obs.DeviceID, obs.Version)
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO device_trace_queue(device_id,version,requested_ns,reason,active,pending)
 VALUES(?,?,?,?,1,1) ON CONFLICT(device_id) DO UPDATE SET
 requested_ns=CASE WHEN active=0 THEN excluded.requested_ns ELSE requested_ns END,
 pending=CASE WHEN active=0 THEN 1 ELSE pending END,active=1,reason=excluded.reason,version=excluded.version`,
		obs.DeviceID, obs.Version, obs.Round.CompletedAt.UnixNano(), reason)
	return err
}
