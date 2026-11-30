package admin

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/iamshaynez/xiaowenz-blog-core/internal/store"
	"github.com/iamshaynez/xiaowenz-blog-core/internal/sysconfig"
)

// dashboard shows the §4 headline numbers.
func (h *Handler) dashboard(w http.ResponseWriter, r *http.Request) {
	since := time.Now().Add(-30 * 24 * time.Hour).Unix()
	active, err1 := h.store.CountSubscribers("active", "")
	pending, err2 := h.store.CountComments("pending")
	pv, uv, err3 := h.store.PageviewStats("", since)
	downloads, err4 := h.store.DownloadStats(since)
	recent, err5 := h.store.ListComments("pending")
	for _, err := range []error{err1, err2, err3, err4, err5} {
		if err != nil {
			h.log.Error("dashboard query", "err", err)
			writeErr(w, http.StatusInternalServerError, "query failed")
			return
		}
	}
	rows := sortedDownloadRows(downloads)
	if len(recent) > 5 {
		recent = recent[:5]
	}
	h.render(w, "dashboard.html", map[string]any{
		"Title":           "仪表盘",
		"ActiveSubs":      active,
		"PendingComments": pending,
		"PV30":            pv,
		"UV30":            uv,
		"Downloads":       rows,
		"RecentPending":   recent,
		"Titles":          h.slugTitles(),
	})
}

// subscribersPage lists with status/q filters, 50 per page.
func (h *Handler) subscribersPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	status, search := q.Get("status"), q.Get("q")
	page, _ := strconv.Atoi(q.Get("page"))
	if page < 1 {
		page = 1
	}
	subs, err := h.store.ListSubscribers(status, search, (page-1)*50, 50)
	if err != nil {
		h.log.Error("list subscribers", "err", err)
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	total, err := h.store.CountSubscribers(status, search)
	if err != nil {
		h.log.Error("count subscribers", "err", err)
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	counts := map[string]int{}
	for _, st := range []string{"active", "pending", "unsubscribed"} {
		if n, err := h.store.CountSubscribers(st, ""); err == nil {
			counts[st] = n
		}
	}
	h.render(w, "subscribers.html", map[string]any{
		"Title": "订阅名单",
		"Subs":  subs, "Total": total, "Page": page,
		"Status": status, "Q": search, "HasMore": page*50 < total,
		"Imported": q.Get("imported"), "Skipped": q.Get("skipped"), "Invalid": q.Get("invalid"),
		"Counts": counts,
	})
}

// importSubscribers ingests a CSV (columns: email[,confirmed]); every row is
// activated immediately — the list comes from an already-verified platform.
func (h *Handler) importSubscribers(w http.ResponseWriter, r *http.Request) {
	file, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "CSV file required")
		return
	}
	defer func() { _ = file.Close() }()
	rows, err := csv.NewReader(io.LimitReader(file, 10<<20)).ReadAll()
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid CSV")
		return
	}
	var emails []string
	for i, row := range rows {
		if len(row) == 0 {
			continue
		}
		email := strings.TrimSpace(row[0])
		if i == 0 && strings.EqualFold(email, "email") {
			continue // header row
		}
		if email != "" {
			emails = append(emails, email)
		}
	}
	imported, skipped, invalid, err := h.store.ImportSubscribers(emails)
	if err != nil {
		h.log.Error("import subscribers", "err", err)
		writeErr(w, http.StatusInternalServerError, "import failed")
		return
	}
	h.log.Info("subscribers imported", "imported", imported, "skipped", skipped, "invalid", invalid)
	h.redirect(w, r, fmt.Sprintf("/admin/subscribers?imported=%d&skipped=%d&invalid=%d",
		imported, skipped, invalid))
}

// exportSubscribers streams the list as CSV.
func (h *Handler) exportSubscribers(w http.ResponseWriter, r *http.Request) {
	subs, err := h.store.ListSubscribers("", "", 0, 1<<30)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="subscribers.csv"`)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"email", "status", "confirmed", "created_at", "confirmed_at"})
	for _, s := range subs {
		confirmed := "0"
		if s.ConfirmedAt > 0 {
			confirmed = "1"
		}
		_ = cw.Write([]string{neutralizeCell(s.Email), s.Status, confirmed,
			strconv.FormatInt(s.CreatedAt, 10), strconv.FormatInt(s.ConfirmedAt, 10)})
	}
	cw.Flush()
}

// neutralizeCell defuses CSV formula injection: RFC 5322 atext lets a local
// part start with =, +, - or @, and a spreadsheet app would execute such a
// cell as a formula on open. The leading quote marks it as text.
func neutralizeCell(v string) string {
	if v == "" {
		return v
	}
	switch v[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + v
	}
	return v
}

// deleteSubscriber removes one row by id.
func (h *Handler) deleteSubscriber(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad id")
		return
	}
	if err := h.store.DeleteSubscriber(id); err != nil {
		writeErr(w, http.StatusBadRequest, "delete failed")
		return
	}
	h.log.Info("subscriber deleted", "id", id)
	h.redirect(w, r, "/admin/subscribers")
}

// commentsPage lists comments by status (default pending).
func (h *Handler) commentsPage(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	if status == "" {
		status = "pending"
	}
	comments, err := h.store.ListComments(status)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	counts := map[string]int{}
	for _, st := range []string{"pending", "approved", "rejected"} {
		if n, err := h.store.CountComments(st); err == nil {
			counts[st] = n
		}
	}
	h.render(w, "comments.html", map[string]any{
		"Title": "评论审核", "Comments": comments, "Status": status, "Counts": counts,
		"Titles": h.slugTitles(),
	})
}

// moderate handles POST approve/reject.
func (h *Handler) moderate(status string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "bad id")
			return
		}
		if err := h.store.ModerateComment(id, status); err != nil {
			writeErr(w, http.StatusBadRequest, "moderation failed")
			return
		}
		h.log.Info("comment moderated via admin", "id", id, "status", status)
		h.redirect(w, r, "/admin/comments")
	}
}

// statsJSON is the machine-readable stats endpoint.
func (h *Handler) statsJSON(w http.ResponseWriter, r *http.Request) {
	since := time.Now().Add(-30 * 24 * time.Hour).Unix()
	pv, uv, err := h.store.PageviewStats("", since)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	downloads, err := h.store.DownloadStats(since)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	active, err := h.store.CountSubscribers("active", "")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	pending, err := h.store.CountComments("pending")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"pv_30d":             pv,
		"uv_30d":             uv,
		"active_subscribers": active,
		"pending_comments":   pending,
		"downloads_30d":      downloads,
	})
}

// statsPage renders the same numbers as a table. ?site= 把整页切到该站口径
// （空 = 本站博客 site=”）：总量/时间线/路径/来源全部跟随，剧集下载为本站
// 专属卡片，仅默认口径显示。
func (h *Handler) statsPage(w http.ResponseWriter, r *http.Request) {
	days := 30
	switch r.URL.Query().Get("days") {
	case "1": // 24 小时快速窗口
		days = 1
	case "7":
		days = 7
	case "90":
		days = 90
	}
	winLabel := fmt.Sprintf("%d 天", days)
	if days == 1 {
		winLabel = "24 小时"
	}
	site := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("site")))
	isBlog := site == ""
	now := time.Now()
	since := now.Add(-time.Duration(days) * 24 * time.Hour)
	pv, uv, err := h.store.PageviewStats(site, since.Unix())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	var downloads []DownloadRow
	if isBlog {
		downloadsMap, err := h.store.DownloadStats(since.Unix())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "query failed")
			return
		}
		downloads = sortedDownloadRows(downloadsMap)
	}
	active, err := h.store.CountSubscribers("active", "")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	pending, err := h.store.CountComments("pending")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}

	// ── 流量时序折线图：全部注册域名各一条序列（不受 ?site= 过滤，
	// 图例负责隔离）＋ 路径/来源维度。24 小时窗口切到小时粒度。──
	tsJSON, err := h.timeseriesJSON(now, since, days)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}

	pathsRaw, err := h.store.PathStats(site, since.Unix(), 20)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	paths := make([]PathRow, 0, len(pathsRaw))
	for _, p := range pathsRaw {
		share := 0
		if pv > 0 {
			share = p.PV * 100 / pv
		}
		paths = append(paths, PathRow{PathStat: p, Share: share, Width: share})
	}

	refsRaw, err := h.store.ReferrerStats(site, since.Unix(), 20)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	refs := make([]RefRow, 0, len(refsRaw))
	for _, rf := range refsRaw {
		share := 0
		if pv > 0 {
			share = rf.PV * 100 / pv
		}
		display := rf.Referrer
		if display == "" {
			display = "直接访问"
		}
		refs = append(refs, RefRow{RefStat: rf, Display: display, Share: share, Width: share})
	}

	// ── 国家 / 搜索维度（与时间线同一窗口口径）──
	countriesRaw, err := h.store.CountryStats(site, since.Unix(), 20)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	countries := make([]CountryRow, 0, len(countriesRaw))
	for _, c := range countriesRaw {
		share := 0
		if pv > 0 {
			share = c.PV * 100 / pv
		}
		countries = append(countries, CountryRow{Code: c.Country, Name: countryName(c.Country), PV: c.PV, UV: c.UV, Share: share, Width: share})
	}

	enginesRaw, err := h.store.SearchEngineStats(site, since.Unix(), 20)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	engines := make([]EngineRow, 0, len(enginesRaw))
	for _, e := range enginesRaw {
		share := 0
		if pv > 0 {
			share = e.PV * 100 / pv
		}
		engines = append(engines, EngineRow{Name: engineName(e.Engine), PV: e.PV, UV: e.UV, Share: share, Width: share})
	}

	keywordsRaw, err := h.store.SearchKeywordStats(site, since.Unix(), 20)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	keywords := make([]KeywordRow, 0, len(keywordsRaw))
	for _, k := range keywordsRaw {
		keywords = append(keywords, KeywordRow{EngineName: engineName(k.Engine), Keyword: k.Keyword, PV: k.PV, UV: k.UV})
	}

	// 每日明细已并入流量时序折线图（悬浮提示承担逐点数值）。

	var downloadCountries []CountryRow
	if isBlog {
		dlRaw, err := h.store.DownloadCountryStats(since.Unix(), 20)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "query failed")
			return
		}
		downloadCountries = make([]CountryRow, 0, len(dlRaw))
		totalDL := 0
		for _, c := range dlRaw {
			totalDL += c.PV
		}
		for _, c := range dlRaw {
			share := 0
			if totalDL > 0 {
				share = c.PV * 100 / totalDL
			}
			downloadCountries = append(downloadCountries, CountryRow{Code: c.Country, Name: countryName(c.Country), PV: c.PV, UV: c.UV, Share: share, Width: share})
		}
	}

	// 多站总览（DAU）：永久层按站聚合，今日数字走 raw。
	siteRows, err := h.store.SiteStats(now.AddDate(0, 0, -29))
	if err != nil {
		h.log.Error("site stats", "err", err)
		siteRows = nil
	}
	siteHost := ""
	if u, err := url.Parse(h.cfg.SiteURL); err == nil {
		siteHost = strings.ToLower(u.Hostname())
	}
	siteLabel := "本站（" + siteHost + "）"
	if !isBlog {
		siteLabel = site
	}
	sites := make([]siteView, 0, len(siteRows))
	for _, r := range siteRows {
		name := r.Site
		if name == "" {
			name = "本站（" + siteHost + "）"
		}
		sites = append(sites, siteView{
			Key: r.Site, Name: name, TodayPV: r.TodayPV, TodayUV: r.TodayUV,
			WeekPV: r.WeekPV, WeekUV: r.WeekUV, MonthPV: r.MonthPV, MonthUV: r.MonthUV,
		})
	}

	h.render(w, "stats.html", map[string]any{
		"Title": "统计", "PV30": pv, "UV30": uv, "Days": days, "WinLabel": winLabel,
		"ActiveSubs": active, "PendingComments": pending, "Downloads": downloads,
		"TSJSON": tsJSON, "Paths": paths, "Referrers": refs, "Sites": sites,
		"Countries": countries, "Engines": engines, "Keywords": keywords,
		"DownloadCountries": downloadCountries,
		"SiteParam":         site, "SiteLabel": siteLabel, "IsBlog": isBlog,
	})
}

// tsPoint / tsSeries 是流量时序折线图的数据行：一个注册域名一条序列，窗口
// 内补零成连续点（D 为 "2006-01-02"，24 小时窗为 "2006-01-02 15"）。
type tsPoint struct {
	D  string `json:"d"`
	PV int    `json:"pv"`
	UV int    `json:"uv"`
}

type tsSeries struct {
	Key    string    `json:"key"` // site 原值（空串 = 本站博客）
	Name   string    `json:"name"`
	Points []tsPoint `json:"points"`
}

// timeseriesJSON builds the multi-domain timeseries embedded in the stats
// page: the blog plus every console-registered stats site, each zero-filled
// across the window. Load failure of the domain list degrades to blog-only
// (fail closed, same as the beacon gate).
func (h *Handler) timeseriesJSON(now, since time.Time, days int) (template.JS, error) {
	siteHost := ""
	if u, err := url.Parse(h.cfg.SiteURL); err == nil {
		siteHost = strings.ToLower(u.Hostname())
	}

	domains, err := sysconfig.LoadStatsSites(h.store)
	if err != nil {
		h.log.Error("load stats sites", "err", err)
		domains = nil
	}
	sort.Strings(domains)

	type keyTime struct{ site, t string }
	lookup := map[keyTime]tsPoint{}
	addPoint := func(site, t string, pv, uv int) {
		lookup[keyTime{site, t}] = tsPoint{D: t, PV: pv, UV: uv}
	}

	hourly := days == 1
	if hourly {
		rows, err := h.store.SiteTimeseriesHourly(since.Unix())
		if err != nil {
			return "", fmt.Errorf("site timeseries hourly: %w", err)
		}
		for _, r := range rows {
			addPoint(r.Site, r.Hour, r.PV, r.UV)
		}
	} else {
		rows, err := h.store.SiteTimeseries(since.Unix())
		if err != nil {
			return "", fmt.Errorf("site timeseries: %w", err)
		}
		for _, r := range rows {
			addPoint(r.Site, r.Day, r.PV, r.UV)
		}
	}

	keys := make([]string, 0, len(domains)+1)
	names := map[string]string{"": "本站（" + siteHost + "）"}
	keys = append(keys, "")
	for _, d := range domains {
		keys = append(keys, d)
		names[d] = d
	}

	var axis []string
	if hourly {
		for i := 0; ; i++ {
			h0 := since.Truncate(time.Hour).Add(time.Duration(i) * time.Hour)
			if h0.After(now) {
				break
			}
			axis = append(axis, h0.Format("2006-01-02 15"))
		}
	} else {
		for i := 0; i <= days; i++ {
			axis = append(axis, since.AddDate(0, 0, i).Format("2006-01-02"))
		}
	}

	series := make([]tsSeries, 0, len(keys))
	for _, k := range keys {
		pts := make([]tsPoint, 0, len(axis))
		for _, t := range axis {
			p, ok := lookup[keyTime{k, t}]
			if !ok {
				p = tsPoint{D: t}
			}
			pts = append(pts, p)
		}
		series = append(series, tsSeries{Key: k, Name: names[k], Points: pts})
	}
	b, err := json.Marshal(series)
	if err != nil {
		return "", fmt.Errorf("marshal timeseries: %w", err)
	}
	return template.JS(b), nil
}

// siteView 是多站总览表的一行（site=空 显示为本站域名；Key 为 URL 参数
// 原值，空串 = 本站默认口径）。
type siteView struct {
	Key, Name        string
	TodayPV, TodayUV int
	WeekPV, WeekUV   int
	MonthPV, MonthUV int
}

// PathRow / RefRow 是带占比与条宽的展示行。
type PathRow struct {
	store.PathStat
	Share, Width int
}

type RefRow struct {
	store.RefStat
	Display      string
	Share, Width int
}

// CountryRow / EngineRow / KeywordRow 是国家与搜索维度的展示行：中文名、
// 占比与条宽都在 Go 侧算好。
type CountryRow struct {
	Code, Name   string
	PV, UV       int
	Share, Width int
}

type EngineRow struct {
	Name         string
	PV, UV       int
	Share, Width int
}

type KeywordRow struct {
	EngineName, Keyword string
	PV, UV              int
}

// engineNames 把搜索引擎 id 翻成中文展示名，未收录的原样显示。
var engineNames = map[string]string{
	"baidu": "百度", "google": "谷歌", "bing": "必应", "sogou": "搜狗",
	"so": "360 搜索", "sm": "神马", "yahoo": "雅虎",
}

func engineName(id string) string {
	if name, ok := engineNames[id]; ok {
		return name
	}
	return id
}

// DownloadRow 是仪表盘条形图的一行：slug、近 30 天次数、条宽百分比（模板不做算术）。
type DownloadRow struct {
	Slug  string
	Count int
	Width int
}

// sortedDownloadRows 把下载量 map 变成降序、带条宽百分比的行。
func sortedDownloadRows(downloads map[string]int) []DownloadRow {
	rows := make([]DownloadRow, 0, len(downloads))
	maxN := 0
	for _, n := range downloads {
		if n > maxN {
			maxN = n
		}
	}
	for slug, n := range downloads {
		w := 100
		if maxN > 0 {
			w = n * 100 / maxN
		}
		if w < 3 && n > 0 {
			w = 3
		}
		rows = append(rows, DownloadRow{Slug: slug, Count: n, Width: w})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Count > rows[j].Count })
	return rows
}
