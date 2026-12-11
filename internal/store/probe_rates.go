package store

import (
	"context"
	"time"
)

// ProbeRatesSQL is also bundled with the offline viewer. Ping follows the
// current address across port changes. TCP belongs to the current endpoint.
// Use hour rollups for complete hours, with minute data only for the two
// partial hours. The intervals are disjoint even for a sub-hour window.
const probeRangesSQL = `WITH bounds AS (
  SELECT (?2+3599)/3600*3600 AS first_hour, ?3/3600*3600 AS last_hour
), ranges(step,lo,hi) AS (
  SELECT 3600, first_hour, last_hour FROM bounds
  UNION ALL SELECT 60, ?2, MIN(?3,first_hour) FROM bounds WHERE ?1=60
  UNION ALL SELECT 60, MAX(first_hour,last_hour), ?3 FROM bounds WHERE ?1=60
)`

const ProbeRatesSQL = probeRangesSQL + `
SELECT d.id, d.name, d.address, d.port,
  COALESCE(SUM(h.replies) FILTER (WHERE h.protocol='ping'),0) AS ping_passed,
  COALESCE(SUM(h.replies+h.timeouts+h.failures) FILTER (WHERE h.protocol='ping'),0) AS ping_total,
  COALESCE(SUM(h.replies) FILTER (WHERE h.protocol='tcp'),0) AS tcp_passed,
  COALESCE(SUM(h.replies+h.timeouts+h.failures) FILTER (WHERE h.protocol='tcp'),0) AS tcp_total
FROM devices d CROSS JOIN ranges w LEFT JOIN device_latency h ON h.device_id=d.id AND h.address=d.address
  AND (h.protocol='ping' OR h.port=d.port) AND h.step=w.step AND h.at>=w.lo AND h.at<w.hi
WHERE w.lo<w.hi
GROUP BY d.id ORDER BY d.id`

type ProbeRateRow struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Address    string `json:"address"`
	Port       int    `json:"port"`
	PingPassed int64  `json:"ping_passed"`
	PingTotal  int64  `json:"ping_total"`
	TCPPassed  int64  `json:"tcp_passed"`
	TCPTotal   int64  `json:"tcp_total"`
}

type ProbeRateReport struct {
	From int64          `json:"from"`
	To   int64          `json:"to"`
	Rows []ProbeRateRow `json:"rows"`
}

func probeRateWindow(now time.Time, duration time.Duration) (step, from, end int64) {
	step = 60
	if duration > latencyFineRetention {
		step = 3600
	}
	end = bucketAt(now.Unix(), step)
	return step, end - int64(duration/time.Second), end
}

func (s *Store) ProbeRates(ctx context.Context, now time.Time, duration time.Duration) (ProbeRateReport, error) {
	return s.WindowProbeRates(ctx, now, ProbeTrendWindow{Duration: duration})
}

func (s *Store) WindowProbeRates(ctx context.Context, now time.Time, window ProbeTrendWindow) (ProbeRateReport, error) {
	step, from, end := window.bounds(now)
	report := ProbeRateReport{From: from, To: end, Rows: []ProbeRateRow{}}
	rows, err := s.reader.QueryContext(ctx, ProbeRatesSQL, step, report.From, end)
	if err != nil {
		return report, err
	}
	defer rows.Close()
	for rows.Next() {
		var row ProbeRateRow
		if err := rows.Scan(&row.ID, &row.Name, &row.Address, &row.Port, &row.PingPassed, &row.PingTotal, &row.TCPPassed, &row.TCPTotal); err != nil {
			return report, err
		}
		report.Rows = append(report.Rows, row)
	}
	return report, rows.Err()
}
