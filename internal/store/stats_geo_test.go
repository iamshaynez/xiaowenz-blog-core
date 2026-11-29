package store

import (
	"testing"
	"time"
)

// ── 写入层：维度列落盘 ──────────────────────────────────────────────

// 浏览明细落盘时带上国家（调用方取自 CF-IPCountry）与写入时解析出的
// 搜索引擎/关键字——查询层才能纯 SQL GROUP BY。
func TestRecordPageviewStoresDimensions(t *testing.T) {
	s := newTestStore(t)
	if err := s.RecordPageview("", "/a", "https://www.baidu.com/s?wd=通胀", "h1", "ua", "JP"); err != nil {
		t.Fatalf("RecordPageview: %v", err)
	}
	var country, engine, keyword string
	if err := s.db.QueryRow(`SELECT country, engine, keyword FROM pageviews LIMIT 1`).
		Scan(&country, &engine, &keyword); err != nil {
		t.Fatalf("query dimensions: %v", err)
	}
	if country != "JP" || engine != "baidu" || keyword != "通胀" {
		t.Errorf("stored = (%q, %q, %q), want (JP, baidu, 通胀)", country, engine, keyword)
	}

	// 无国家头与非搜索来源都落空串，不报错。
	if err := s.RecordPageview("", "/b", "https://x.com/home", "h2", "ua", ""); err != nil {
		t.Fatalf("RecordPageview empty dims: %v", err)
	}
	var blank string
	if err := s.db.QueryRow(`SELECT country FROM pageviews WHERE path='/b'`).Scan(&blank); err != nil || blank != "" {
		t.Errorf("empty country stored = %q, err %v", blank, err)
	}
}

// ── 国家维度：raw 精确路径 + 站点隔离 ────────────────────────────────

func TestCountryStatsRawPath(t *testing.T) {
	s := newTestStore(t)
	seed := []struct{ country, ip string }{
		{"JP", "ip1"}, {"JP", "ip2"}, {"JP", "ip1"}, // PV3 UV2
		{"US", "ip3"},
		{"", "ip4"},
		{"T1", "ip5"},
	}
	for i, x := range seed {
		s.now = func() time.Time { return time.Date(2026, 11, 7, 10, i, 0, 0, time.Local) }
		if err := s.RecordPageview("", "/a", "", x.ip, "ua", x.country); err != nil {
			t.Fatal(err)
		}
	}
	s.now = func() time.Time { return time.Date(2026, 11, 7, 11, 0, 0, 0, time.Local) }

	rows, err := s.CountryStats("", s.now().Add(-24*time.Hour).Unix(), 20)
	if err != nil {
		t.Fatalf("CountryStats: %v", err)
	}
	want := []CountryStat{
		{Country: "JP", PV: 3, UV: 2},
		{Country: "", PV: 1, UV: 1},
		{Country: "T1", PV: 1, UV: 1},
		{Country: "US", PV: 1, UV: 1},
	}
	if len(rows) != len(want) {
		t.Fatalf("rows = %+v, want %d 行", rows, len(want))
	}
	for i, w := range want {
		if rows[i] != w {
			t.Errorf("rows[%d] = %+v, want %+v（按 PV 降序、同分按码序）", i, rows[i], w)
		}
	}
}

func TestCountryStatsSiteIsolation(t *testing.T) {
	s := newTestStore(t)
	if err := s.RecordPageview("", "/blog", "", "h1", "ua", "JP"); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordPageview("ask.xiaowenz.com", "/q", "", "a1", "ua", "US"); err != nil {
		t.Fatal(err)
	}
	rows, err := s.CountryStats("", 0, 20)
	if err != nil {
		t.Fatalf("CountryStats: %v", err)
	}
	if len(rows) != 1 || rows[0].Country != "JP" {
		t.Errorf("blog rows = %+v, want 仅 JP（站点隔离）", rows)
	}
	rows, err = s.CountryStats("ask.xiaowenz.com", 0, 20)
	if err != nil {
		t.Fatalf("CountryStats: %v", err)
	}
	if len(rows) != 1 || rows[0].Country != "US" {
		t.Errorf("ask rows = %+v, want 仅 US", rows)
	}
}

// ── 永久层合并：明细被清理后的历史日照常出数，且不双计 ────────────────

// rollup（已清理）+ raw（今天）合并出完整窗口；同一天既聚合又未清理时
// 只计一份。
func TestCountryStatsMergeBeyondRetention(t *testing.T) {
	s := newTestStore(t)
	now := time.Date(2026, 11, 7, 9, 0, 0, 0, time.Local)
	old := now.AddDate(0, 0, -40)
	for i, x := range []struct{ country, ip string }{
		{"JP", "o1"}, {"US", "o2"}, {"US", "o3"},
	} {
		s.now = func() time.Time { return old.Add(time.Duration(i) * time.Minute) }
		if err := s.RecordPageview("", "/old", "", x.ip, "ua", x.country); err != nil {
			t.Fatal(err)
		}
	}
	s.now = func() time.Time { return now }
	if err := s.RecordPageview("", "/today", "", "t1", "ua", "JP"); err != nil {
		t.Fatal(err)
	}

	if _, _, err := s.CompactPageviews(now, 30*24*time.Hour); err != nil {
		t.Fatalf("CompactPageviews: %v", err)
	}

	rows, err := s.CountryStats("", 0, 20)
	if err != nil {
		t.Fatalf("CountryStats: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %+v, want JP/US 两行", rows)
	}
	if rows[0] != (CountryStat{Country: "JP", PV: 2, UV: 2}) {
		t.Errorf("JP = %+v, want PV2 UV2（rollup 1 + 今日 raw 1）", rows[0])
	}
	if rows[1] != (CountryStat{Country: "US", PV: 2, UV: 2}) {
		t.Errorf("US = %+v, want PV2 UV2（仅永久层）", rows[1])
	}
}

// 聚合了但明细还没清（清理前的过渡态）：不得把 rollup 和 raw 各算一遍。
func TestCountryStatsNoDoubleCount(t *testing.T) {
	s := newTestStore(t)
	now := time.Date(2026, 11, 7, 9, 0, 0, 0, time.Local)
	yesterday := now.AddDate(0, 0, -1)
	for i, ip := range []string{"ip1", "ip2"} {
		s.now = func() time.Time { return yesterday.Add(time.Duration(i) * time.Minute) }
		if err := s.RecordPageview("", "/a", "", ip, "ua", "JP"); err != nil {
			t.Fatal(err)
		}
	}
	s.now = func() time.Time { return now }
	if _, _, err := s.CompactPageviews(now, 365*24*time.Hour); err != nil {
		t.Fatalf("CompactPageviews: %v", err)
	}
	rows, err := s.CountryStats("", 0, 20)
	if err != nil {
		t.Fatalf("CountryStats: %v", err)
	}
	if len(rows) != 1 || rows[0].PV != 2 || rows[0].UV != 2 {
		t.Errorf("rows = %+v, want JP PV2 UV2（单份）", rows)
	}
}

// ── 搜索引擎与关键字维度 ────────────────────────────────────────────

func TestSearchEngineAndKeywordStats(t *testing.T) {
	s := newTestStore(t)
	seed := []struct{ ref, ip string }{
		{"https://www.baidu.com/s?wd=通胀", "ip1"},
		{"https://www.baidu.com/s?wd=通胀", "ip1"}, // 同访客再来：PV2 UV1
		{"https://www.baidu.com/s?wd=加息", "ip2"},
		{"https://www.google.com/", "ip3"}, // 引擎命中、无关键字
		{"https://x.com/home", "ip4"},      // 非搜索来源：不进搜索维度
		{"", "ip5"},                        // 直接访问：同上
	}
	for i, x := range seed {
		s.now = func() time.Time { return time.Date(2026, 11, 7, 10, i, 0, 0, time.Local) }
		if err := s.RecordPageview("", "/a", x.ref, x.ip, "ua", ""); err != nil {
			t.Fatal(err)
		}
	}
	s.now = func() time.Time { return time.Date(2026, 11, 7, 11, 0, 0, 0, time.Local) }
	since := s.now().Add(-24 * time.Hour).Unix()

	engines, err := s.SearchEngineStats("", since, 20)
	if err != nil {
		t.Fatalf("SearchEngineStats: %v", err)
	}
	wantEngines := []EngineStat{
		{Engine: "baidu", PV: 3, UV: 2},
		{Engine: "google", PV: 1, UV: 1},
	}
	if len(engines) != len(wantEngines) {
		t.Fatalf("engines = %+v, want %+v", engines, wantEngines)
	}
	for i, w := range wantEngines {
		if engines[i] != w {
			t.Errorf("engines[%d] = %+v, want %+v", i, engines[i], w)
		}
	}

	kws, err := s.SearchKeywordStats("", since, 20)
	if err != nil {
		t.Fatalf("SearchKeywordStats: %v", err)
	}
	wantKws := []KeywordStat{
		{Engine: "baidu", Keyword: "通胀", PV: 2, UV: 1},
		{Engine: "baidu", Keyword: "加息", PV: 1, UV: 1},
	}
	if len(kws) != len(wantKws) {
		t.Fatalf("keywords = %+v, want %+v", kws, wantKws)
	}
	for i, w := range wantKws {
		if kws[i] != w {
			t.Errorf("keywords[%d] = %+v, want %+v", i, kws[i], w)
		}
	}
}

func TestSearchStatsMergeBeyondRetention(t *testing.T) {
	s := newTestStore(t)
	now := time.Date(2026, 11, 7, 9, 0, 0, 0, time.Local)
	old := now.AddDate(0, 0, -40)
	for i, x := range []struct{ ref, ip string }{
		{"https://www.baidu.com/s?wd=旧词", "o1"},
		{"https://www.google.com/", "o2"},
	} {
		s.now = func() time.Time { return old.Add(time.Duration(i) * time.Minute) }
		if err := s.RecordPageview("", "/old", x.ref, x.ip, "ua", ""); err != nil {
			t.Fatal(err)
		}
	}
	s.now = func() time.Time { return now }
	if err := s.RecordPageview("", "/today", "https://www.sogou.com/web?query=新词", "t1", "ua", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CompactPageviews(now, 30*24*time.Hour); err != nil {
		t.Fatalf("CompactPageviews: %v", err)
	}

	engines, err := s.SearchEngineStats("", 0, 20)
	if err != nil {
		t.Fatalf("SearchEngineStats: %v", err)
	}
	want := []EngineStat{
		{Engine: "baidu", PV: 1, UV: 1},
		{Engine: "google", PV: 1, UV: 1},
		{Engine: "sogou", PV: 1, UV: 1},
	}
	if len(engines) != len(want) {
		t.Fatalf("engines = %+v, want %+v（rollup + 今日 raw 合并）", engines, want)
	}
	for i, w := range want {
		if engines[i] != w {
			t.Errorf("engines[%d] = %+v, want %+v", i, engines[i], w)
		}
	}

	kws, err := s.SearchKeywordStats("", 0, 20)
	if err != nil {
		t.Fatalf("SearchKeywordStats: %v", err)
	}
	if len(kws) != 2 || kws[0] != (KeywordStat{Engine: "baidu", Keyword: "旧词", PV: 1, UV: 1}) ||
		kws[1] != (KeywordStat{Engine: "sogou", Keyword: "新词", PV: 1, UV: 1}) {
		t.Errorf("keywords = %+v, want 旧词/新词 各 1", kws)
	}
}

// ── 剧集下载的国家维度（downloads 不清理，纯 raw GROUP BY） ──────────

func TestDownloadCountryStats(t *testing.T) {
	s := newTestStore(t)
	for _, x := range []struct{ slug, ip, country string }{
		{"ep1", "h1", "JP"}, {"ep1", "h2", "JP"}, {"ep1", "h3", "US"}, {"ep2", "h4", ""},
	} {
		if _, err := s.RecordDownloadDedup(x.slug, x.ip, "ua", "", x.country); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.DownloadCountryStats(0, 20)
	if err != nil {
		t.Fatalf("DownloadCountryStats: %v", err)
	}
	want := []CountryStat{
		{Country: "JP", PV: 2, UV: 2},
		{Country: "", PV: 1, UV: 1},
		{Country: "US", PV: 1, UV: 1},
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

// ── Compactor 把完结日滚进两张新的永久层 ─────────────────────────────

func TestCompactPageviewsRollsCountryAndSearch(t *testing.T) {
	s := newTestStore(t)
	now := time.Date(2026, 11, 7, 9, 0, 0, 0, time.Local)
	day := now.AddDate(0, 0, -3)
	seed := []struct{ ref, ip, country string }{
		{"https://www.baidu.com/s?wd=词一", "ip1", "JP"},
		{"https://www.baidu.com/s?wd=词一", "ip1", "JP"}, // 同访客 PV2 UV1
		{"https://www.google.com/", "ip2", "JP"},
		{"", "ip3", "US"},
	}
	for i, x := range seed {
		s.now = func() time.Time { return day.Add(time.Duration(i) * time.Minute) }
		if err := s.RecordPageview("", "/a", x.ref, x.ip, "ua", x.country); err != nil {
			t.Fatal(err)
		}
	}
	s.now = func() time.Time { return now }
	if _, _, err := s.CompactPageviews(now, 30*24*time.Hour); err != nil {
		t.Fatalf("CompactPageviews: %v", err)
	}

	dayKey := day.Format("2006-01-02")
	var jpPV, jpUV int
	if err := s.db.QueryRow(
		`SELECT pv, uv FROM daily_country_stats WHERE site='' AND day=? AND country='JP'`, dayKey).
		Scan(&jpPV, &jpUV); err != nil {
		t.Fatalf("daily_country_stats JP: %v", err)
	}
	if jpPV != 3 || jpUV != 2 {
		t.Errorf("JP rollup = %d/%d, want 3/2", jpPV, jpUV)
	}
	var usPV int
	if err := s.db.QueryRow(
		`SELECT pv FROM daily_country_stats WHERE site='' AND day=? AND country='US'`, dayKey).Scan(&usPV); err != nil {
		t.Fatalf("daily_country_stats US: %v", err)
	}
	if usPV != 1 {
		t.Errorf("US rollup = %d, want 1", usPV)
	}

	var kwPV, kwUV int
	if err := s.db.QueryRow(
		`SELECT pv, uv FROM daily_search_stats WHERE site='' AND day=? AND engine='baidu' AND keyword='词一'`, dayKey).
		Scan(&kwPV, &kwUV); err != nil {
		t.Fatalf("daily_search_stats: %v", err)
	}
	if kwPV != 2 || kwUV != 1 {
		t.Errorf("keyword rollup = %d/%d, want 2/1", kwPV, kwUV)
	}
	var engineRows int
	if err := s.db.QueryRow(
		`SELECT COUNT(*) FROM daily_search_stats WHERE site='' AND day=?`, dayKey).Scan(&engineRows); err != nil {
		t.Fatal(err)
	}
	if engineRows != 3 { // baidu/词一、google/''、US 无搜索来源不进表
		t.Errorf("search rollup rows = %d, want 3", engineRows)
	}

	// 幂等：重跑不叠加。
	if _, _, err := s.CompactPageviews(now, 30*24*time.Hour); err != nil {
		t.Fatalf("CompactPageviews again: %v", err)
	}
	if err := s.db.QueryRow(
		`SELECT pv FROM daily_country_stats WHERE site='' AND day=? AND country='JP'`, dayKey).Scan(&jpPV); err != nil {
		t.Fatal(err)
	}
	if jpPV != 3 {
		t.Errorf("重跑后 JP pv = %d, want 3（幂等重算非叠加）", jpPV)
	}
}
