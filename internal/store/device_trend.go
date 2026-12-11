package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

type ProbeTrendWindow struct {
	Duration time.Duration
	Step     time.Duration
	End      time.Time // Fixed end, or zero for a rolling window.
}

func (w ProbeTrendWindow) bounds(now time.Time) (step, from, end int64) {
	if w.End.IsZero() {
		return probeRateWindow(now, w.Duration)
	}
	return 60, w.End.Add(-w.Duration).Unix(), w.End.Unix()
}

type ProbeTrendMinute struct {
	RTTMillis *float64 `json:"ms,omitempty"`
	Timeout   bool     `json:"timeout,omitempty"`
}

func readProbeTrends(ctx context.Context, tx *sql.Tx, views []DeviceView, at time.Time, window ProbeTrendWindow) error {
	deviceIDs := make([]int64, 0, len(views))
	byID := make(map[int64]*DeviceView, len(views))
	for i := range views {
		id := views[i].ID
		deviceIDs = append(deviceIDs, id)
		byID[id] = &views[i]
	}
	ids, err := json.Marshal(deviceIDs)
	if err != nil {
		return err
	}
	sourceStep, first, end := window.bounds(at)
	stepSeconds := int64(window.Step / time.Second)
	bucketCount := int((end - first + stepSeconds - 1) / stepSeconds)
	// Start all curves at the same source bucket and use sample counts when
	// averaging RTT over multiple buckets. A single timeout marks the interval.
	// Whole-hour rollups can only be used if no chart bucket splits an hour.
	ranges := `WITH ranges(step,lo,hi) AS (VALUES (?1,?2,?3))`
	if stepSeconds%3600 == 0 && first%3600 == 0 {
		ranges = probeRangesSQL
	}
	rows, err := tx.QueryContext(ctx, ranges+`
		SELECT h.device_id, h.protocol, (h.at - ?2) / ?4 AS bucket,
		       SUM(h.replies), SUM(h.total_ns), SUM(h.timeouts)
		FROM json_each(?5) j
		CROSS JOIN devices d
		CROSS JOIN ranges w
		CROSS JOIN device_latency h
		WHERE d.id = j.value AND h.device_id = d.id AND h.address = d.address
		  AND h.step = w.step AND h.at >= w.lo AND h.at < w.hi
		  AND (h.replies > 0 OR h.timeouts > 0)
		GROUP BY h.device_id, h.protocol, bucket
	`, sourceStep, first, end, stepSeconds, string(ids))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, bucket, replies, total, timeouts int64
		var protocol string
		if err := rows.Scan(&id, &protocol, &bucket, &replies, &total, &timeouts); err != nil {
			return err
		}
		view := byID[id]
		trend := &view.PingTrend
		if protocol == "tcp" {
			trend = &view.TCPTrend
		}
		if *trend == nil {
			*trend = make([]ProbeTrendMinute, bucketCount)
		}
		point := &(*trend)[bucket]
		point.Timeout = timeouts > 0
		if replies > 0 {
			ms := float64(total) / float64(replies) / float64(time.Millisecond)
			point.RTTMillis = &ms
		}
	}
	return rows.Err()
}
