package store

import (
	"context"
	_ "embed"
	"encoding/json"
	"time"
)

//go:embed patrol_report.sql
var PatrolReportSQL string

type PatrolInterval struct {
	Device int64  `json:"device"`
	Name   string `json:"name"`
	Code   string `json:"code"`
	Area   int64  `json:"area"`
	State  string `json:"state"`
	Start  int64  `json:"start"`
	Finish int64  `json:"finish"`
	Ending string `json:"ending"`
}

func (s *Store) PatrolReport(ctx context.Context, from, to, now time.Time, area int64) ([]PatrolInterval, error) {
	rows, err := s.reader.QueryContext(ctx, PatrolReportSQL, from.UnixMilli(), to.UnixMilli(), now.UnixMilli(), area)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	intervals := []PatrolInterval{}
	for rows.Next() {
		var span PatrolInterval
		if err := rows.Scan(&span.Device, &span.Name, &span.Code, &span.Area, &span.State, &span.Start, &span.Finish, &span.Ending); err != nil {
			return nil, err
		}
		intervals = append(intervals, span)
	}
	return intervals, rows.Err()
}

// The patrol drilldown also includes samples from an explicitly registered path at the current device address.
const RelatedPathSQL = `SELECT p.name,l.at_ns/1000000 AS at,coalesce(json_extract(l.sample,'$.reached'),0) AS reached,
 coalesce(json_array_length(l.sample,'$.hops'),0) AS hops
 FROM devices d JOIN probe_paths p ON p.address=d.address JOIN path_latency l ON l.path_id=p.id AND l.address=d.address
 WHERE d.id=?1 AND l.at_ns>=?2*1000000 AND l.at_ns<?3*1000000 ORDER BY l.at_ns DESC LIMIT 50`

type RelatedPathSample struct {
	Name    string
	At      time.Time
	Reached bool
	Hops    int
}

func (s *Store) RelatedPathSamples(ctx context.Context, id, from, to int64) ([]RelatedPathSample, error) {
	rows, err := s.reader.QueryContext(ctx, RelatedPathSQL, id, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var samples []RelatedPathSample
	for rows.Next() {
		var sample RelatedPathSample
		var at int64
		if err := rows.Scan(&sample.Name, &at, &sample.Reached, &sample.Hops); err != nil {
			return nil, err
		}
		sample.At = time.UnixMilli(at)
		samples = append(samples, sample)
	}
	return samples, rows.Err()
}

type DeviceTrace struct {
	Reason string
	PathSample
}

// A text cursor preserves SQLite nanosecond precision in both Go and sql.js.
const HopSamplesSQL = `SELECT CAST(started_ns AS TEXT) AS cursor, sample
 FROM device_traces WHERE device_id=?1 AND started_ns>=CAST(?2 AS INTEGER)*1000000 AND started_ns<CAST(?3 AS INTEGER)*1000000
 AND started_ns<CAST(?4 AS INTEGER) ORDER BY started_ns DESC LIMIT ?5`

type HopSample struct {
	Cursor string          `json:"cursor"`
	Sample json.RawMessage `json:"sample"`
}

func (s *Store) HopSamples(ctx context.Context, id, from, to, before int64, limit int) ([]HopSample, error) {
	rows, err := s.reader.QueryContext(ctx, HopSamplesSQL, id, from, to, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []HopSample{}
	for rows.Next() {
		var sample HopSample
		var raw string
		if err := rows.Scan(&sample.Cursor, &raw); err != nil {
			return nil, err
		}
		sample.Sample = json.RawMessage(raw)
		result = append(result, sample)
	}
	return result, rows.Err()
}

const DeviceTraceSQL = `SELECT reason,sample FROM device_traces WHERE device_id=?1 AND started_ns>=?2*1000000 AND started_ns<?3*1000000 ORDER BY started_ns DESC LIMIT 50`

func (s *Store) DeviceTraces(ctx context.Context, id int64, from, to time.Time) ([]DeviceTrace, error) {
	rows, err := s.reader.QueryContext(ctx, DeviceTraceSQL, id, from.UnixMilli(), to.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []DeviceTrace
	for rows.Next() {
		var trace DeviceTrace
		var raw string
		if err := rows.Scan(&trace.Reason, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &trace.PathSample); err != nil {
			return nil, err
		}
		result = append(result, trace)
	}
	return result, rows.Err()
}
