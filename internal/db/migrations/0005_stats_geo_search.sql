-- +goose Up
-- 统计维度扩展：国家/地区（CF-IPCountry 请求头，无头=空串「未知」）与搜索
-- 来源（referrer 写入时解析出的 engine/keyword）。两张永久日聚合层与
-- daily_stats 同构：明细按保留期清理后，90 天窗口仍可出国家与关键字报表。
ALTER TABLE pageviews ADD COLUMN country TEXT NOT NULL DEFAULT '';
ALTER TABLE pageviews ADD COLUMN engine  TEXT NOT NULL DEFAULT '';
ALTER TABLE pageviews ADD COLUMN keyword TEXT NOT NULL DEFAULT '';
ALTER TABLE downloads ADD COLUMN country TEXT NOT NULL DEFAULT '';

CREATE TABLE daily_country_stats (
    site    TEXT NOT NULL DEFAULT '',
    day     TEXT NOT NULL,
    country TEXT NOT NULL DEFAULT '',
    pv      INTEGER NOT NULL,
    uv      INTEGER NOT NULL,
    PRIMARY KEY (site, day, country)
);

CREATE TABLE daily_search_stats (
    site    TEXT NOT NULL DEFAULT '',
    day     TEXT NOT NULL,
    engine  TEXT NOT NULL,
    keyword TEXT NOT NULL DEFAULT '',
    pv      INTEGER NOT NULL,
    uv      INTEGER NOT NULL,
    PRIMARY KEY (site, day, engine, keyword)
);

-- +goose Down
DROP TABLE IF EXISTS daily_search_stats;
DROP TABLE IF EXISTS daily_country_stats;
ALTER TABLE downloads DROP COLUMN country;
ALTER TABLE pageviews DROP COLUMN keyword;
ALTER TABLE pageviews DROP COLUMN engine;
ALTER TABLE pageviews DROP COLUMN country;
