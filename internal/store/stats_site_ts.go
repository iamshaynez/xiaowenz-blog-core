package store

import (
	"database/sql"
	"fmt"
)

// 全站时序（管理台折线图的数据地基）：与 PageviewTimeseries 同一套双层口径
// 的多站形态——窗口落在保留期内走 raw 精确路径（GROUP BY site, day）；
// 更宽的窗口合并 daily_stats 永久层与未聚合的 raw 天，raw 兜底按 (site, day)
// 对排除防双计。

// SiteDayStat 是单站在单日的 PV/UV（Site 空串 = 博客本站）。
type SiteDayStat struct {
	Site string
	Day  string // YYYY-MM-DD（本地时区）
	PV   int
	UV   int
}

// SiteTimeseries returns per-site per-day PV/UV since the epoch second.
// 按 (site, day) 升序返回，稀疏（零流量日不出行，连续序列由展示层补零）。
func (s *Store) SiteTimeseries(since int64) ([]SiteDayStat, error) {
	if !s.useRollupStats(since) {
		return scanSiteDayRows(s.db.Query(
			`SELECT site, date(created_at,'unixepoch','localtime'), COUNT(*), COUNT(DISTINCT ip_hash)
			 FROM pageviews WHERE created_at>=? GROUP BY 1, 2 ORDER BY 1, 2`, since))
	}

	rows, err := s.db.Query(
		`SELECT site, day, pv, uv FROM daily_stats
		 WHERE day >= date(?,'unixepoch','localtime') ORDER BY 1, 2`, since)
	if err != nil {
		return nil, fmt.Errorf("site timeseries rollup: %w", err)
	}
	out, err := collectSiteDayRows(rows)
	if err != nil {
		return nil, err
	}

	// raw 兜底：daily_stats 缺位的 (site, day) 对（含今天）。
	rows, err = s.db.Query(
		`SELECT site, date(created_at,'unixepoch','localtime'), COUNT(*), COUNT(DISTINCT ip_hash)
		 FROM pageviews
		 WHERE created_at>=?
		   AND NOT EXISTS (SELECT 1 FROM daily_stats d
		                   WHERE d.site=pageviews.site
		                     AND d.day=date(pageviews.created_at,'unixepoch','localtime'))
		 GROUP BY 1, 2 ORDER BY 1, 2`, since)
	if err != nil {
		return nil, fmt.Errorf("site timeseries raw tail: %w", err)
	}
	tail, err := collectSiteDayRows(rows)
	if err != nil {
		return nil, err
	}
	// 两个来源按 (site, day) 有序且互斥，整体仍有序。
	return append(out, tail...), nil
}

// SiteHourStat 是单站在单小时的 PV/UV（24 小时窗折线用；小时层不落永久层，
// 只覆盖保留期内的 raw）。
type SiteHourStat struct {
	Site string
	Hour string // YYYY-MM-DD HH（本地时区）
	PV   int
	UV   int
}

// SiteTimeseriesHourly returns per-site per-hour PV/UV since the epoch second.
func (s *Store) SiteTimeseriesHourly(since int64) ([]SiteHourStat, error) {
	rows, err := s.db.Query(
		`SELECT site, strftime('%Y-%m-%d %H', created_at,'unixepoch','localtime'),
		        COUNT(*), COUNT(DISTINCT ip_hash)
		 FROM pageviews WHERE created_at>=? GROUP BY 1, 2 ORDER BY 1, 2`, since)
	if err != nil {
		return nil, fmt.Errorf("site timeseries hourly: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []SiteHourStat
	for rows.Next() {
		var h SiteHourStat
		if err := rows.Scan(&h.Site, &h.Hour, &h.PV, &h.UV); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func scanSiteDayRows(rows *sql.Rows, err error) ([]SiteDayStat, error) {
	if err != nil {
		return nil, fmt.Errorf("site timeseries: %w", err)
	}
	return collectSiteDayRows(rows)
}

func collectSiteDayRows(rows *sql.Rows) ([]SiteDayStat, error) {
	defer closeRows(rows)
	var out []SiteDayStat
	for rows.Next() {
		var d SiteDayStat
		if err := rows.Scan(&d.Site, &d.Day, &d.PV, &d.UV); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
