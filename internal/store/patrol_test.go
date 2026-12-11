package store

import (
	"math"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"netpatrol/internal/monitor"
)

func TestHopSamplesWindowAndCursor(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "hops.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.db.ExecContext(ctx, `INSERT INTO areas(id,name) VALUES(1,'area');
 INSERT INTO devices(id,code,name,area_id,address,port) VALUES
 (1,'one','one',1,'127.0.0.1',554),(2,'two','two',1,'127.0.0.2',554)`)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().Truncate(time.Millisecond)
	for _, delta := range []time.Duration{-1, 0, 1, 2, time.Millisecond} {
		for _, id := range []int{1, 2} {
			_, err = db.db.ExecContext(ctx, "INSERT INTO device_traces VALUES(?,?,'test','{}')", id, start.Add(delta).UnixNano())
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	read := func(before int64) []HopSample {
		t.Helper()
		batch, err := db.HopSamples(ctx, 1, start.UnixMilli(), start.UnixMilli()+1, before, 2)
		if err != nil {
			t.Fatal(err)
		}
		return batch
	}
	cursor := func(delta int64) string { return strconv.FormatInt(start.UnixNano()+delta, 10) }
	first := read(math.MaxInt64)
	if len(first) != 2 || first[0].Cursor != cursor(2) || first[1].Cursor != cursor(1) {
		t.Fatal(first)
	}
	next := read(start.UnixNano() + 1)
	if len(next) != 1 || next[0].Cursor != cursor(0) || string(next[0].Sample) != "{}" {
		t.Fatal(next)
	}
}

func TestUpgradePatrolHistory(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "upgrade.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.db.ExecContext(ctx, `
 INSERT INTO areas(id,name) VALUES(1,'area');
 INSERT INTO devices(id,code,name,area_id,address,port) VALUES(1,'test','test',1,'127.0.0.1',8080);
 INSERT INTO state_events(device_id,area_id,area_name,version,at_ns,event) VALUES
 (1,1,'area',1,10000000000,'{"current":"down"}'),
 (1,1,'area',1,15000000000,'{"current":"healthy","previous":"down"}'),
 (1,1,'area',1,70000000000,'{"current":"partial"}');
 DROP TRIGGER patrol_device_change;
 DROP TABLE patrol_spans;
 ALTER TABLE probe_settings DROP COLUMN device_path_interval_ns;
 INSERT INTO probe_settings VALUES(1,1000000000,2000000000,10000000000,60000000000,600000000000);
 `)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	stats, err := db.PatrolReport(ctx, time.Unix(0, 0), time.Unix(100, 0), time.Unix(100, 0), 1)
	if err != nil || len(stats) != 4 {
		t.Fatal(stats, err)
	}
	if stats[1].Finish != 15000 || stats[1].Ending != "healthy" || stats[2].Finish != 15000 || stats[2].Ending != "gap" {
		t.Fatalf("legacy spans=%+v", stats)
	}
	settings, err := db.Settings(ctx)
	if err != nil || settings != monitor.DefaultSettings() {
		t.Fatal(settings, err)
	}
}

func TestPatrolEpisodesAndAutomaticTraces(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "patrol.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	area, err := db.SaveArea(ctx, 0, "东门", "", "")
	if err != nil {
		t.Fatal(err)
	}
	input := DeviceInput{Name: "设备", Address: "127.0.0.1", Port: 554, AreaID: area, Enabled: true}
	id, err := db.SaveDevice(ctx, 0, input)
	if err != nil {
		t.Fatal(err)
	}
	target := monitor.Target{IP: netip.MustParseAddr(input.Address), Port: 554}
	base := time.Now().Truncate(time.Second)
	at := func(sec int) time.Time { return base.Add(time.Duration(sec) * time.Second) }
	record := func(sec int, ping, tcp monitor.Outcome, sent bool) {
		t.Helper()
		r := monitor.Round{Target: target, StartedAt: at(sec), CompletedAt: at(sec), Ping: monitor.Result{Outcome: ping}, TCP: monitor.Result{Outcome: tcp}}
		if sent {
			r.EchoSentAt = at(sec)
		}
		if err := db.Record(ctx, []Observation{{DeviceID: id, Version: 1, Round: r}}); err != nil {
			t.Fatal(err)
		}
	}
	due := func(sec, count int) PathTask {
		t.Helper()
		tasks, err := db.DuePathChecks(ctx, at(sec), 2)
		if err != nil || len(tasks) != count {
			t.Fatalf("at %d: tasks=%v error=%v want=%d", sec, tasks, err, count)
		}
		if count == 0 {
			return PathTask{}
		}
		if !tasks[0].Device || tasks[0].Address != target.IP {
			t.Fatal(tasks)
		}
		return tasks[0]
	}
	record(0, monitor.LocalError, monitor.Passed, false)
	due(1, 0)
	record(10, monitor.Timeout, monitor.Passed, true)
	first := due(11, 1)
	if first.Reason != "Ping 丢包" {
		t.Fatal(first)
	}
	record(12, monitor.Passed, monitor.Passed, true)
	sample := PathSample{Address: target.IP, Started: at(11), Completed: at(13), Result: monitor.TraceResult{Reached: true}}
	if err := db.RecordPathCheck(ctx, first, sample); err != nil {
		t.Fatal(err)
	}
	due(19, 0)
	record(20, monitor.Timeout, monitor.Refused, true)
	record(30, monitor.Timeout, monitor.Refused, true)
	for _, sec := range []int{40, 50, 60, 70} {
		record(sec, monitor.Timeout, monitor.Refused, true)
	}
	due(72, 0)
	settings := monitor.DefaultSettings()
	settings.DevicePathInterval = time.Minute
	if err := db.SaveSettings(ctx, settings); err != nil {
		t.Fatal(err)
	}
	repeat := due(73, 1)
	if err := db.RecordPathCheck(ctx, repeat, PathSample{Address: target.IP, Started: at(73), Completed: at(74)}); err != nil {
		t.Fatal(err)
	}
	record(80, monitor.Passed, monitor.Refused, true)
	record(90, monitor.Passed, monitor.Passed, true)
	due(134, 0)
	// A service restart breaks continuity even when the same state resumes.
	if err := db.ResetMonitoring(ctx, at(140)); err != nil {
		t.Fatal(err)
	}
	record(150, monitor.Timeout, monitor.Timeout, true)
	task := due(151, 1)
	record(160, monitor.Timeout, monitor.Timeout, true)
	spans, err := db.PatrolReport(ctx, at(25), at(200), at(200), area)
	if err != nil {
		t.Fatal(err)
	}
	var down []PatrolInterval
	for _, s := range spans {
		if s.State == "down" {
			down = append(down, s)
		}
	}
	if len(down) != 2 || down[0].Start != at(20).UnixMilli() || down[0].Finish != at(80).UnixMilli() || down[0].Ending != "partial" || down[1].Finish != at(160).UnixMilli() || down[1].Ending != "gap" {
		t.Fatalf("down spans=%+v", down)
	}
	for sec, want := range map[int]string{19: "healthy", 20: "down", 79: "down", 80: "partial", 149: "", 160: "down", 161: ""} {
		rows, err := db.PatrolReport(ctx, at(sec), at(sec), at(200), area)
		if err != nil {
			t.Fatal(err)
		}
		var observed []string
		for _, row := range rows {
			if row.State != "" {
				observed = append(observed, row.State)
			}
		}
		if len(observed) > 1 || strings.Join(observed, "") != want {
			t.Errorf("state at %d = %v, want %q", sec, observed, want)
		}
	}
	traces, err := db.DeviceTraces(ctx, id, at(0), at(90))
	if err != nil || len(traces) != 2 || !traces[1].Result.Reached {
		t.Fatal(traces, err)
	}
	if traces[1].Episode == "" || traces[0].Episode == traces[1].Episode || traces[0].Interval != time.Minute || traces[1].Interval != 5*time.Minute {
		t.Fatalf("trace did not retain its trigger and interval: %+v", traces)
	}
	input.Address = "127.0.0.2"
	if _, err := db.SaveDevice(ctx, id, input); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordPathCheck(ctx, task, PathSample{Address: task.Address, Started: at(151), Completed: at(172)}); err != nil {
		t.Fatal(err)
	}
	due(1000, 0)
	traces, err = db.DeviceTraces(ctx, id, at(0), at(200))
	if err != nil || len(traces) != 2 {
		t.Fatal(traces, err)
	}
}
