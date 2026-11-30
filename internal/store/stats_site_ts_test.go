package store

import (
	"testing"
	"time"
)

// ── 全站日时序（折线图数据地基）：一个查询返回所有站的逐日 PV/UV ──────

func TestSiteTimeseriesRawPath(t *testing.T) {
	s := newTestStore(t)
	s.now = func() time.Time { return time.Date(2026, 11, 7, 10, 0, 0, 0, time.Local) }
	seed := []struct{ site, ip string }{
		{"", "b1"}, {"", "b1"}, {"", "b2"}, // 本站 PV3 UV2
		{"ask.xiaowenz.com", "a1"},
		{"ask.xiaowenz.com", "a2"},
		{"card.xiaowenz.com", "c1"},
	}
	for i, x := range seed {
		s.now = func() time.Time { return time.Date(2026, 11, 7, 10, i, 0, 0, time.Local) }
		if err := s.RecordPageview(x.site, "/p", "", x.ip, "ua", ""); err != nil {
			t.Fatal(err)
		}
	}
	s.now = func() time.Time { return time.Date(2026, 11, 7, 11, 0, 0, 0, time.Local) }

	rows, err := s.SiteTimeseries(s.now().Add(-24 * time.Hour).Unix())
	if err != nil {
		t.Fatalf("SiteTimeseries: %v", err)
	}
	want := []SiteDayStat{
		{Site: "", Day: "2026-11-07", PV: 3, UV: 2},
		{Site: "ask.xiaowenz.com", Day: "2026-11-07", PV: 2, UV: 2},
		{Site: "card.xiaowenz.com", Day: "2026-11-07", PV: 1, UV: 1},
	}
	if len(rows) != len(want) {
		t.Fatalf("rows = %+v, want %d 行", rows, len(want))
	}
	for i, w := range want {
		if rows[i] != w {
			t.Errorf("rows[%d] = %+v, want %+v（按 site, day 排序）", i, rows[i], w)
		}
	}
}

// 明细被清理的历史日由永久层补齐，且同日聚合+raw 残留不双计。
func TestSiteTimeseriesMergeBeyondRetention(t *testing.T) {
	s := newTestStore(t)
	now := time.Date(2026, 11, 7, 9, 0, 0, 0, time.Local)
	old := now.AddDate(0, 0, -40)
	for i, x := range []struct{ site, ip string }{
		{"", "o1"}, {"ask.xiaowenz.com", "o2"},
	} {
		s.now = func() time.Time { return old.Add(time.Duration(i) * time.Minute) }
		if err := s.RecordPageview(x.site, "/old", "", x.ip, "ua", ""); err != nil {
			t.Fatal(err)
		}
	}
	s.now = func() time.Time { return now }
	if err := s.RecordPageview("ask.xiaowenz.com", "/today", "", "t1", "ua", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CompactPageviews(now, 30*24*time.Hour); err != nil {
		t.Fatalf("CompactPageviews: %v", err)
	}

	rows, err := s.SiteTimeseries(0)
	if err != nil {
		t.Fatalf("SiteTimeseries: %v", err)
	}
	want := []SiteDayStat{
		{Site: "", Day: old.Format("2006-01-02"), PV: 1, UV: 1},
		{Site: "ask.xiaowenz.com", Day: old.Format("2006-01-02"), PV: 1, UV: 1},
		{Site: "ask.xiaowenz.com", Day: now.Format("2006-01-02"), PV: 1, UV: 1},
	}
	if len(rows) != len(want) {
		t.Fatalf("rows = %+v, want %d 行（本站旧日 + ask 旧日 + ask 今日）", rows, len(want))
	}
	for i, w := range want {
		if rows[i] != w {
			t.Errorf("rows[%d] = %+v, want %+v", i, rows[i], w)
		}
	}
}

// 聚合了但明细未清理（过渡态）：同日只计一份。
func TestSiteTimeseriesNoDoubleCount(t *testing.T) {
	s := newTestStore(t)
	now := time.Date(2026, 11, 7, 9, 0, 0, 0, time.Local)
	yesterday := now.AddDate(0, 0, -1)
	for i, ip := range []string{"ip1", "ip2"} {
		s.now = func() time.Time { return yesterday.Add(time.Duration(i) * time.Minute) }
		if err := s.RecordPageview("", "/a", "", ip, "ua", ""); err != nil {
			t.Fatal(err)
		}
	}
	s.now = func() time.Time { return now }
	if _, _, err := s.CompactPageviews(now, 365*24*time.Hour); err != nil {
		t.Fatalf("CompactPageviews: %v", err)
	}
	rows, err := s.SiteTimeseries(0)
	if err != nil {
		t.Fatalf("SiteTimeseries: %v", err)
	}
	if len(rows) != 1 || rows[0].PV != 2 || rows[0].UV != 2 {
		t.Errorf("rows = %+v, want 单份 PV2 UV2", rows)
	}
}

// ── 全站小时时序（24 小时窗） ────────────────────────────────────────

func TestSiteTimeseriesHourly(t *testing.T) {
	s := newTestStore(t)
	base := time.Date(2026, 11, 7, 14, 0, 0, 0, time.Local)
	seed := []struct{ site, ip string }{
		{"", "b1"}, {"", "b1"}, // 本站 14 点 PV2 UV1
		{"ask.xiaowenz.com", "a1"}, // ask 15 点 PV1
	}
	for i, x := range seed {
		hour := 0
		if i >= 2 {
			hour = 1 // 第三条落 15 点
		}
		s.now = func() time.Time { return base.Add(time.Duration(hour) * time.Hour).Add(5 * time.Minute) }
		if err := s.RecordPageview(x.site, "/p", "", x.ip, "ua", ""); err != nil {
			t.Fatal(err)
		}
	}
	s.now = func() time.Time { return base.Add(2 * time.Hour) }

	rows, err := s.SiteTimeseriesHourly(s.now().Add(-3 * time.Hour).Unix())
	if err != nil {
		t.Fatalf("SiteTimeseriesHourly: %v", err)
	}
	want := []SiteHourStat{
		{Site: "", Hour: "2026-11-07 14", PV: 2, UV: 1},
		{Site: "ask.xiaowenz.com", Hour: "2026-11-07 15", PV: 1, UV: 1},
	}
	if len(rows) != len(want) {
		t.Fatalf("rows = %+v, want %+v", rows, want)
	}
	for i, w := range want {
		if rows[i] != w {
			t.Errorf("rows[%d] = %+v, want %+v", i, rows[i], w)
		}
	}
}
