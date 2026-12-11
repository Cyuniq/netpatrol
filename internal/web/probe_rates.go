package web

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"netpatrol/internal/store"
)

func (app *application) probeRates(w http.ResponseWriter, r *http.Request) {
	hours, err := strconv.Atoi(r.URL.Query().Get("hours"))
	if err != nil || hours < 1 || hours > int(store.LatencyRetention/time.Hour) {
		http.Error(w, "时长须为 1 到 720 之间的整数小时", http.StatusBadRequest)
		return
	}
	report, err := app.store.ProbeRates(r.Context(), time.Now(), time.Duration(hours)*time.Hour)
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(report)
}
