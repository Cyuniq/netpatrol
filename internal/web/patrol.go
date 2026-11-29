package web

import (
	"encoding/json"
	"net/http"
	"time"

	"netpatrol/internal/store"
)

func (app *application) patrol(w http.ResponseWriter, r *http.Request) {
	areas, err := app.store.Areas(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	app.render(w, "patrol", http.StatusOK, struct {
		Areas []store.Area
		Area  int64
		Now   int64
	}{areas, positiveID(r.URL.Query().Get("area")), time.Now().UnixMilli()})
}
func (app *application) patrolData(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, to := positiveID(q.Get("from")), positiveID(q.Get("to"))
	if from == 0 || to <= from || to > time.Now().Add(time.Minute).UnixMilli() || to-from > 180*24*time.Hour.Milliseconds() {
		http.Error(w, "请选择 180 天以内的有效时段", 400)
		return
	}
	spans, err := app.store.PatrolReport(r.Context(), time.UnixMilli(from), time.UnixMilli(to), time.Now(), positiveID(q.Get("area")))
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(spans)
}

type deviceTracePage struct {
	ID       int64
	Interval time.Duration
	From, To int64
	Reason   string
	Traces   []store.DeviceTrace
	Related  []store.RelatedPathSample
}

func (app *application) loadTraces(r *http.Request, id int64) (deviceTracePage, error) {
	q := r.URL.Query()
	from, to := positiveID(q.Get("from")), positiveID(q.Get("to"))
	end := time.Now().Add(time.Millisecond)
	if to > 0 {
		end = time.UnixMilli(to)
	}
	settings, err := app.store.Settings(r.Context())
	panel := deviceTracePage{ID: id, Interval: settings.DevicePathInterval, From: from, To: to}
	if err != nil {
		return panel, err
	}
	panel.Reason, err = app.store.ActiveDeviceTrace(r.Context(), id)
	if err != nil {
		return panel, err
	}
	if from > 0 && to > from {
		panel.Related, err = app.store.RelatedPathSamples(r.Context(), id, from, to)
		if err != nil {
			return panel, err
		}
	}
	panel.Traces, err = app.store.DeviceTraces(r.Context(), id, time.UnixMilli(from), end)
	return panel, err
}
func (app *application) tracePanel(w http.ResponseWriter, r *http.Request) {
	panel, err := app.loadTraces(r, positiveID(r.PathValue("id")))
	if err != nil {
		fail(w, err)
		return
	}
	app.render(w, "device-traces", 200, panel)
}
