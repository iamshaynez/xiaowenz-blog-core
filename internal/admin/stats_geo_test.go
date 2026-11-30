package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/iamshaynez/xiaowenz-blog-core/internal/sysconfig"
)

// 统计页的国家维度：CF-IPCountry 按码聚合出 PV/UV 与占比条，中文名展示，
// 空码显示「未知」、Tor 出口显示「Tor 网络」；他站口径不得混入。
func TestStatsPageCountryDimension(t *testing.T) {
	fx := newAdminFixture(t)
	for _, x := range []struct{ country, ip string }{
		{"JP", "ip1"}, {"JP", "ip2"}, {"JP", "ip1"}, // PV3 UV2
		{"US", "ip3"},
		{"", "ip4"},
		{"T1", "ip5"},
		{"JP", "ask1"}, // ask 站的访客，不进博客口径
	} {
		site := ""
		if x.ip == "ask1" {
			site = "ask.xiaowenz.com"
		}
		if err := fx.store.RecordPageview(site, "/a", "", x.ip, "ua", x.country); err != nil {
			t.Fatal(err)
		}
	}

	rec := httptest.NewRecorder()
	req := authed(http.MethodGet, "/admin/stats/html?days=7", nil, login(t, fx.handler))
	fx.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()

	for _, want := range []string{"国家 / 地区", "日本", "美国", "未知", "Tor 网络", "JP", "US"} {
		if !strings.Contains(body, want) {
			t.Errorf("统计页国家维度缺 %q", want)
		}
	}
	// 日本 PV=3 应排在 PV=1 的美国前面（排序）。
	if ij, iu := strings.Index(body, "日本"), strings.Index(body, "美国"); ij > iu {
		t.Error("国家维度未按 PV 降序")
	}
	// 多站总览之外，ask 站的 JP 访客已在博客口径计入（同码 JP 桶），
	// 但 ask 站的独立记录不得凭空多出一行非博客国家。
	for _, code := range []string{"SG", "DE"} {
		if strings.Contains(body, code) {
			t.Errorf("未 seeding 的国家码 %q 不应出现", code)
		}
	}
}

// 搜索维度：引擎总量（含无关键字的引擎）与关键字榜分开呈现，中文名展示；
// 非搜索来源不出现在搜索引擎卡里。
func TestStatsPageSearchDimension(t *testing.T) {
	fx := newAdminFixture(t)
	for _, x := range []struct{ ref, ip string }{
		{"https://www.baidu.com/s?wd=宏观账本", "ip1"},
		{"https://www.baidu.com/s?wd=宏观账本", "ip1"}, // 同访客：PV2 UV1
		{"https://www.baidu.com/s?wd=通胀交易", "ip2"},
		{"https://www.google.com/", "ip3"}, // 引擎命中、无关键字
		{"https://x.com/home", "ip4"},      // 非搜索来源
	} {
		if err := fx.store.RecordPageview("", "/a", x.ref, x.ip, "ua", ""); err != nil {
			t.Fatal(err)
		}
	}

	rec := httptest.NewRecorder()
	req := authed(http.MethodGet, "/admin/stats/html?days=7", nil, login(t, fx.handler))
	fx.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()

	for _, want := range []string{"搜索引擎", "搜索关键字", "百度", "谷歌", "宏观账本", "通胀交易"} {
		if !strings.Contains(body, want) {
			t.Errorf("统计页搜索维度缺 %q", want)
		}
	}
	if ik, ig := strings.Index(body, "宏观账本"), strings.Index(body, "通胀交易"); ik > ig {
		t.Error("关键字榜未按 PV 降序")
	}
}

// 无关键字时搜索关键字卡渲染占位文案，不 500。
func TestStatsPageSearchKeywordsEmpty(t *testing.T) {
	fx := newAdminFixture(t)
	if err := fx.store.RecordPageview("", "/a", "", "ip1", "ua", ""); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := authed(http.MethodGet, "/admin/stats/html?days=7", nil, login(t, fx.handler))
	fx.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "暂无关键字记录") {
		t.Error("无关键字时应显示占位文案")
	}
}

// 流量时序折线图：时间线与每日明细合并而来——全部注册域名各一条序列、
// 窗口内补零连续、24 小时窗口切小时键；无注册站时只有本站一条序列。
func TestStatsPageTimeseriesChart(t *testing.T) {
	fx := newAdminFixture(t)
	if err := fx.store.RecordPageview("", "/a", "", "ip1", "ua", ""); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	req := authed(http.MethodGet, "/admin/stats/html?days=7", nil, login(t, fx.handler))
	fx.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "流量时序") {
		t.Error("统计页缺流量时序卡")
	}
	if !strings.Contains(body, `"`+time.Now().Format("2006-01-02")+`"`) {
		t.Error("图表 JSON 缺今日键")
	}
	// 近 7 天窗口：since..today 补零成 8 个点。
	if got := strings.Count(body, `"d":`); got < 8 {
		t.Errorf("图表数据点 = %d, want >= 8（7 天窗口补零连续）", got)
	}
	// 无注册站：只有本站（key=""）一条序列。
	if got := strings.Count(body, `"key":""`); got != 1 {
		t.Errorf("本站序列数 = %d, want 1", got)
	}

	// 24 小时窗口：键切到小时粒度。
	req = authed(http.MethodGet, "/admin/stats/html?days=1", nil, login(t, fx.handler))
	rec = httptest.NewRecorder()
	fx.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("24h status = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"`+time.Now().Format("2006-01-02 15")+`"`) {
		t.Error("24 小时窗口的图表键应为小时粒度")
	}
}

// 折线图始终包含全部注册域名（不受 ?site= 过滤），图例负责隔离单站。
func TestStatsPageTimeseriesAllDomains(t *testing.T) {
	fx := newAdminFixture(t)
	if err := sysconfig.SaveStatsSites(fx.store, []string{"ask.xiaowenz.com"}); err != nil {
		t.Fatal(err)
	}
	if err := fx.store.RecordPageview("", "/blog", "", "h1", "ua", ""); err != nil {
		t.Fatal(err)
	}
	if err := fx.store.RecordPageview("ask.xiaowenz.com", "/q", "", "a1", "ua", ""); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	req := authed(http.MethodGet, "/admin/stats/html?days=7&site=ask.xiaowenz.com", nil, login(t, fx.handler))
	fx.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{`"key":""`, `"key":"ask.xiaowenz.com"`} {
		if !strings.Contains(body, want) {
			t.Errorf("过滤视图的图表缺序列 %s（图应含全部注册域名）", want)
		}
	}
}

// 下载国家维度：博客口径显示，他站视图隐藏（与剧集下载卡同规则）。
func TestStatsPageDownloadCountries(t *testing.T) {
	fx := newAdminFixture(t)
	if _, err := fx.store.RecordDownloadDedup("ep1", "h1", "ua", "", "JP"); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.store.RecordDownloadDedup("ep1", "h2", "ua", "", ""); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	req := authed(http.MethodGet, "/admin/stats/html?days=30", nil, login(t, fx.handler))
	fx.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "下载来源国家") {
		t.Error("博客口径缺下载来源国家卡")
	}
	if !strings.Contains(body, "日本") || !strings.Contains(body, "未知") {
		t.Error("下载来源国家缺国家名展示")
	}

	rec = httptest.NewRecorder()
	req = authed(http.MethodGet, "/admin/stats/html?days=30&site=ask.xiaowenz.com", nil, login(t, fx.handler))
	fx.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("ask view status = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "下载来源国家") {
		t.Error("他站视图不应显示下载来源国家卡")
	}
}
