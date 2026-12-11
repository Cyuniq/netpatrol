package web

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"netpatrol/internal/store"
)

type devicePeriod struct {
	TrendKey, RangeFrom, RangeTo string
}

const dateMinute = "2006-01-02T15:04"

func deviceRange(query url.Values, now time.Time) (deviceTrendRange, devicePeriod, error) {
	key := query.Get("trend")
	if key != "fixed" {
		if key == "custom" {
			key = query.Get("hours") + "h"
		}
		trend := selectedDeviceTrend(key)
		period := devicePeriod{TrendKey: trend.Key}
		if trend == defaultDeviceTrend {
			period.TrendKey = ""
		}
		return trend, period, nil
	}
	period := devicePeriod{"fixed", query.Get("from"), query.Get("to")}
	from, fromErr := time.ParseInLocation(dateMinute, period.RangeFrom, time.Local)
	to, toErr := time.ParseInLocation(dateMinute, period.RangeTo, time.Local)
	if fromErr != nil || toErr != nil || !to.After(from) || to.After(now) || from.Before(now.Truncate(time.Hour).Add(-store.LatencyRetention)) || to.Sub(from) > store.LatencyRetention {
		return deviceTrendRange{}, period, errors.New("请选择最近 30 天内的过去时段，结束时间须晚于开始时间")
	}
	fineFrom := now.Truncate(time.Minute).Add(-24 * time.Hour)
	for _, edge := range []time.Time{from, to} {
		if edge.Before(fineFrom) && edge.Unix()%3600 != 0 {
			return deviceTrendRange{}, period, errors.New("超过 24 小时的探测数据仅保留小时汇总，请将较早的时间边界选在整点。查询该时刻的离线设备可使用巡检分析")
		}
	}
	duration := to.Sub(from)
	for _, preset := range deviceTrendRanges {
		if preset.Window.Duration >= duration && (!from.Before(fineFrom) || preset.Window.Step >= time.Hour) {
			return deviceTrendRange{"fixed", "固定起止时间", preset.StepLabel, store.ProbeTrendWindow{
				Duration: duration, Step: preset.Window.Step, End: to,
			}}, period, nil
		}
	}
	return deviceTrendRange{}, period, errors.New("查询时段超过 30 天")
}

type deviceTrendRange struct {
	Key, Label, StepLabel string
	Window                store.ProbeTrendWindow
}

var defaultDeviceTrend = deviceTrendRange{
	"24h", "近 24 小时", "1 小时", store.ProbeTrendWindow{Duration: 24 * time.Hour, Step: time.Hour},
}

var deviceTrendRanges = []deviceTrendRange{
	{"15m", "近 15 分钟", "1 分钟", store.ProbeTrendWindow{Duration: 15 * time.Minute, Step: time.Minute}},
	{"30m", "近 30 分钟", "1 分钟", store.ProbeTrendWindow{Duration: 30 * time.Minute, Step: time.Minute}},
	{"1h", "近 1 小时", "1 分钟", store.ProbeTrendWindow{Duration: time.Hour, Step: time.Minute}},
	{"6h", "近 6 小时", "5 分钟", store.ProbeTrendWindow{Duration: 6 * time.Hour, Step: 5 * time.Minute}},
	defaultDeviceTrend,
	{"7d", "近 7 天", "4 小时", store.ProbeTrendWindow{Duration: 7 * 24 * time.Hour, Step: 4 * time.Hour}},
	{"30d", "近 30 天", "12 小时", store.ProbeTrendWindow{Duration: store.LatencyRetention, Step: 12 * time.Hour}},
}

func selectedDeviceTrend(key string) deviceTrendRange {
	for _, trend := range deviceTrendRanges {
		if trend.Key == key {
			return trend
		}
	}
	if raw, ok := strings.CutSuffix(key, "h"); ok {
		hours, err := strconv.Atoi(raw)
		if err == nil && hours >= 1 && hours <= int(store.LatencyRetention/time.Hour) {
			return deviceTrendRange{fmt.Sprintf("%dh", hours), fmt.Sprintf("近 %d 小时", hours), "1 小时",
				store.ProbeTrendWindow{Duration: time.Duration(hours) * time.Hour, Step: time.Hour}}
		}
	}
	return defaultDeviceTrend
}
