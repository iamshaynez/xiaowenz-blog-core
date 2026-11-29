package store

import (
	"database/sql"
	"fmt"
	"sort"
)

// 国家/搜索维度的聚合查询：与 PageviewStats 同一套双层口径——窗口落在保留
// 期内走 raw 精确路径；更宽的窗口合并永久层（daily_country_stats /
// daily_search_stats）与尚未聚合的 raw 天，raw 兜底按 (site, day) 对排除防
// 双计。聚合在 Go 侧按 PV 降序、同分按标识升序合并后再截 limit。

// CountryStat 是单个国家/地区（CF-IPCountry 原值，空串=未知）的 PV/UV。
type CountryStat struct {
	Country string
	PV      int
	UV      int
}

// CountryStats returns top countries by PV since the epoch second, scoped to
// one site ("" = the blog).
func (s *Store) CountryStats(site string, since int64, limit int) ([]CountryStat, error) {
	if !s.useRollupStats(since) {
		return scanCountryRows(s.db.Query(
			`SELECT country, COUNT(*), COUNT(DISTINCT ip_hash) FROM pageviews
			 WHERE site=? AND created_at>=? GROUP BY country ORDER BY 2 DESC, country LIMIT ?`,
			site, since, limit))
	}

	rows, err := s.db.Query(
		`SELECT country, SUM(pv), SUM(uv) FROM daily_country_stats
		 WHERE site=? AND day >= date(?,'unixepoch','localtime') GROUP BY country`, site, since)
	if err != nil {
		return nil, fmt.Errorf("country stats rollup: %w", err)
	}
	acc := map[string]*CountryStat{}
	if err := accumulateCountry(rows, acc); err != nil {
		return nil, err
	}

	rows, err = s.db.Query(
		`SELECT country, COUNT(*), COUNT(DISTINCT ip_hash) FROM pageviews
		 WHERE site=? AND created_at>=?
		   AND NOT EXISTS (SELECT 1 FROM daily_stats d
		                   WHERE d.site=pageviews.site
		                     AND d.day=date(pageviews.created_at,'unixepoch','localtime'))
		 GROUP BY country`, site, since)
	if err != nil {
		return nil, fmt.Errorf("country stats raw tail: %w", err)
	}
	if err := accumulateCountry(rows, acc); err != nil {
		return nil, err
	}

	out := make([]CountryStat, 0, len(acc))
	for _, v := range acc {
		out = append(out, *v)
	}
	sortCountryStats(out)
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func scanCountryRows(rows *sql.Rows, err error) ([]CountryStat, error) {
	if err != nil {
		return nil, fmt.Errorf("country stats: %w", err)
	}
	defer closeRows(rows)
	var out []CountryStat
	for rows.Next() {
		var c CountryStat
		if err := rows.Scan(&c.Country, &c.PV, &c.UV); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func accumulateCountry(rows *sql.Rows, acc map[string]*CountryStat) error {
	defer closeRows(rows)
	for rows.Next() {
		var c CountryStat
		if err := rows.Scan(&c.Country, &c.PV, &c.UV); err != nil {
			return err
		}
		if cur, ok := acc[c.Country]; ok {
			cur.PV += c.PV
			cur.UV += c.UV
		} else {
			acc[c.Country] = &c
		}
	}
	return rows.Err()
}

func sortCountryStats(out []CountryStat) {
	sort.Slice(out, func(i, j int) bool {
		if out[i].PV != out[j].PV {
			return out[i].PV > out[j].PV
		}
		return out[i].Country < out[j].Country
	})
}

// EngineStat 是单个搜索引擎（engine id，如 baidu）的 PV/UV，关键字有无不计。
type EngineStat struct {
	Engine string
	PV     int
	UV     int
}

// KeywordStat 是单个 (engine, keyword) 组合的 PV/UV；只含有关键字的行。
type KeywordStat struct {
	Engine  string
	Keyword string
	PV      int
	UV      int
}

// SearchEngineStats returns top search engines by PV since the epoch second,
// scoped to one site ("" = the blog). 引擎总量的永久层口径是对
// daily_search_stats 全行（含无关键字的行）按 engine 求和。
func (s *Store) SearchEngineStats(site string, since int64, limit int) ([]EngineStat, error) {
	if !s.useRollupStats(since) {
		return scanEngineRows(s.db.Query(
			`SELECT engine, COUNT(*), COUNT(DISTINCT ip_hash) FROM pageviews
			 WHERE site=? AND created_at>=? AND engine!='' GROUP BY engine ORDER BY 2 DESC, engine LIMIT ?`,
			site, since, limit))
	}

	rows, err := s.db.Query(
		`SELECT engine, SUM(pv), SUM(uv) FROM daily_search_stats
		 WHERE site=? AND day >= date(?,'unixepoch','localtime') GROUP BY engine`, site, since)
	if err != nil {
		return nil, fmt.Errorf("search engine stats rollup: %w", err)
	}
	acc := map[string]*EngineStat{}
	if err := accumulateEngine(rows, acc); err != nil {
		return nil, err
	}

	rows, err = s.db.Query(
		`SELECT engine, COUNT(*), COUNT(DISTINCT ip_hash) FROM pageviews
		 WHERE site=? AND created_at>=? AND engine!=''
		   AND NOT EXISTS (SELECT 1 FROM daily_stats d
		                   WHERE d.site=pageviews.site
		                     AND d.day=date(pageviews.created_at,'unixepoch','localtime'))
		 GROUP BY engine`, site, since)
	if err != nil {
		return nil, fmt.Errorf("search engine stats raw tail: %w", err)
	}
	if err := accumulateEngine(rows, acc); err != nil {
		return nil, err
	}

	out := make([]EngineStat, 0, len(acc))
	for _, v := range acc {
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].PV != out[j].PV {
			return out[i].PV > out[j].PV
		}
		return out[i].Engine < out[j].Engine
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func scanEngineRows(rows *sql.Rows, err error) ([]EngineStat, error) {
	if err != nil {
		return nil, fmt.Errorf("search engine stats: %w", err)
	}
	defer closeRows(rows)
	var out []EngineStat
	for rows.Next() {
		var e EngineStat
		if err := rows.Scan(&e.Engine, &e.PV, &e.UV); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func accumulateEngine(rows *sql.Rows, acc map[string]*EngineStat) error {
	defer closeRows(rows)
	for rows.Next() {
		var e EngineStat
		if err := rows.Scan(&e.Engine, &e.PV, &e.UV); err != nil {
			return err
		}
		if cur, ok := acc[e.Engine]; ok {
			cur.PV += e.PV
			cur.UV += e.UV
		} else {
			acc[e.Engine] = &e
		}
	}
	return rows.Err()
}

// SearchKeywordStats returns top (engine, keyword) pairs by PV since the epoch
// second, scoped to one site ("" = the blog). 只有真正拿到关键字的访问会出现。
func (s *Store) SearchKeywordStats(site string, since int64, limit int) ([]KeywordStat, error) {
	if !s.useRollupStats(since) {
		return scanKeywordRows(s.db.Query(
			`SELECT engine, keyword, COUNT(*), COUNT(DISTINCT ip_hash) FROM pageviews
			 WHERE site=? AND created_at>=? AND keyword!=''
			 GROUP BY engine, keyword ORDER BY 3 DESC, engine, keyword LIMIT ?`,
			site, since, limit))
	}

	rows, err := s.db.Query(
		`SELECT engine, keyword, SUM(pv), SUM(uv) FROM daily_search_stats
		 WHERE site=? AND day >= date(?,'unixepoch','localtime') AND keyword!=''
		 GROUP BY engine, keyword`, site, since)
	if err != nil {
		return nil, fmt.Errorf("search keyword stats rollup: %w", err)
	}
	acc := map[keywordKey]*KeywordStat{}
	if err := accumulateKeyword(rows, acc); err != nil {
		return nil, err
	}

	rows, err = s.db.Query(
		`SELECT engine, keyword, COUNT(*), COUNT(DISTINCT ip_hash) FROM pageviews
		 WHERE site=? AND created_at>=? AND keyword!=''
		   AND NOT EXISTS (SELECT 1 FROM daily_stats d
		                   WHERE d.site=pageviews.site
		                     AND d.day=date(pageviews.created_at,'unixepoch','localtime'))
		 GROUP BY engine, keyword`, site, since)
	if err != nil {
		return nil, fmt.Errorf("search keyword stats raw tail: %w", err)
	}
	if err := accumulateKeyword(rows, acc); err != nil {
		return nil, err
	}

	out := make([]KeywordStat, 0, len(acc))
	for _, v := range acc {
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].PV != out[j].PV {
			return out[i].PV > out[j].PV
		}
		if out[i].Engine != out[j].Engine {
			return out[i].Engine < out[j].Engine
		}
		return out[i].Keyword < out[j].Keyword
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func scanKeywordRows(rows *sql.Rows, err error) ([]KeywordStat, error) {
	if err != nil {
		return nil, fmt.Errorf("search keyword stats: %w", err)
	}
	defer closeRows(rows)
	var out []KeywordStat
	for rows.Next() {
		var k KeywordStat
		if err := rows.Scan(&k.Engine, &k.Keyword, &k.PV, &k.UV); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// keywordKey 标识一个 (engine, keyword) 聚合桶。
type keywordKey struct{ engine, keyword string }

func accumulateKeyword(rows *sql.Rows, acc map[keywordKey]*KeywordStat) error {
	defer closeRows(rows)
	for rows.Next() {
		var k KeywordStat
		if err := rows.Scan(&k.Engine, &k.Keyword, &k.PV, &k.UV); err != nil {
			return err
		}
		id := keywordKey{k.Engine, k.Keyword}
		if cur, ok := acc[id]; ok {
			cur.PV += k.PV
			cur.UV += k.UV
		} else {
			acc[id] = &k
		}
	}
	return rows.Err()
}

// DownloadCountryStats returns top countries for episode downloads since the
// epoch second. downloads 表不做保留期清理，纯 raw 一条查询即可覆盖全窗口。
func (s *Store) DownloadCountryStats(since int64, limit int) ([]CountryStat, error) {
	return scanCountryRows(s.db.Query(
		`SELECT country, COUNT(*), COUNT(DISTINCT ip_hash) FROM downloads
		 WHERE created_at>=? GROUP BY country ORDER BY 2 DESC, country LIMIT ?`, since, limit))
}

// closeRows 统一收尾，查询函数体保持一行 defer 的节奏。
func closeRows(rows *sql.Rows) { _ = rows.Close() }
