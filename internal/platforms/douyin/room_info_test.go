package douyin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dtv/internal/platforms/common"
)

func newTestDouyinClient() *Client {
	return &Client{
		http:         common.NewHttpClient(),
		roomIDs:      make(map[string]string),
		offlineCache: make(map[string]time.Time),
	}
}

func withMockDouyinEndpoints(t *testing.T, srvURL string) {
	t.Helper()
	oldHome := urlLiveHome
	oldEnter := urlRoomEnter
	oldReflow := urlReflow
	urlLiveHome = srvURL + "/"
	urlRoomEnter = srvURL + "/webcast/room/web/enter/"
	urlReflow = srvURL + "/webcast/room/reflow/info/"
	t.Cleanup(func() {
		urlLiveHome = oldHome
		urlRoomEnter = oldEnter
		urlReflow = oldReflow
	})
}

func escapedStateHTML(stateJSON string) string {
	b, _ := json.Marshal(stateJSON)
	// Strip outer quotes so it matches the escaped JS string body inside live.douyin.com SSR HTML.
	escaped := string(b[1 : len(b)-1])
	return `<!doctype html><html><script>self.__pace_f.push([1,"` + escaped + `"])</script></html>`
}

func TestResolveRoom_WebEnterPrimaryLiveNoReflow(t *testing.T) {
	var homeCalls, enterCalls, reflowCalls atomic.Int32
	var gotEnterCookie, gotEnterQuery string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			homeCalls.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "ttwid", Value: "test-ttwid", Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/webcast/room/web/enter/":
			enterCalls.Add(1)
			gotEnterCookie = r.Header.Get("Cookie")
			gotEnterQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"status_code":0,"data":{"data":[{"id_str":"7723648731555318591","status":2,"title":"测试直播间","owner":{"nickname":"测试主播","avatar_thumb":{"url_list":["https://img/a.png"]}},"stream_url":{"flv_pull_url":{"FULL_HD1":"https://stream/uhd.flv"}}}],"user":{"nickname":"备用昵称"}}}`))
		case "/webcast/room/reflow/info/":
			reflowCalls.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	withMockDouyinEndpoints(t, srv.URL)

	c := newTestDouyinClient()
	bundle, err := c.resolveRoom("662843050230", false, true)
	if err != nil {
		t.Fatalf("resolveRoom failed: %v", err)
	}
	if homeCalls.Load() != 1 || enterCalls.Load() != 1 || reflowCalls.Load() != 0 {
		t.Fatalf("unexpected call counts: home=%d enter=%d reflow=%d", homeCalls.Load(), enterCalls.Load(), reflowCalls.Load())
	}
	if !strings.Contains(gotEnterCookie, "ttwid=test-ttwid") {
		t.Errorf("web/enter must send synced ttwid cookie, got %q", gotEnterCookie)
	}
	for _, want := range []string{
		"app_name=douyin_web",
		"enter_from=web_live",
		"live_id=1",
		"web_rid=662843050230",
		"is_need_double_stream=false",
		"aid=6383",
		"compress=gzip",
		"device_platform=web",
		"browser_language=zh-CN",
		"browser_platform=Win32",
		"browser_name=Edge",
		"browser_version=125.0.0.0",
		"msToken=",
		"a_bogus=",
	} {
		if !strings.Contains(gotEnterQuery, want) {
			t.Errorf("web/enter query missing %q: %s", want, gotEnterQuery)
		}
	}
	if bundle.InternalID != "7723648731555318591" || bundle.Room.Owner.Nickname != "测试主播" {
		t.Errorf("unexpected bundle: %+v", bundle)
	}
}

func TestResolveRoom_Issue195Reflow10033DoesNotFail(t *testing.T) {
	var reflowCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			http.SetCookie(w, &http.Cookie{Name: "ttwid", Value: "test-ttwid", Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/webcast/room/web/enter/":
			_, _ = w.Write([]byte(`{"status_code":0,"data":{"data":[{"id_str":"7722527551360912179","status":4,"title":"每日一吃"}],"user":{"nickname":"SL.乔","avatar_thumb":{"url_list":["https://img/u.png"]}}}}`))
		case "/webcast/room/reflow/info/":
			reflowCalls.Add(1)
			_, _ = w.Write([]byte(`{"status_code":10033,"data":{"message":"forbidden","prompts":"Server upgrading. Please try again."},"extra":{"now":1798363682651}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	withMockDouyinEndpoints(t, srv.URL)

	c := newTestDouyinClient()
	info, err := c.StreamInfo("646421726887", "", true)
	if err != nil {
		t.Fatalf("StreamInfo must tolerate reflow 10033 when web/enter succeeds, got: %v", err)
	}
	if info.IsLive || info.Title != "每日一吃" || info.Nickname != "SL.乔" || info.Avatar != "https://img/u.png" {
		t.Fatalf("unexpected StreamInfo: %+v", info)
	}
	if reflowCalls.Load() != 1 {
		t.Errorf("expected 1 soft reflow attempt, got %d", reflowCalls.Load())
	}
}

func TestResolveRoom_Cached10033FallsBackWithoutDuplicateReflow(t *testing.T) {
	var reflowCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			http.SetCookie(w, &http.Cookie{Name: "ttwid", Value: "test-ttwid", Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/webcast/room/web/enter/":
			_, _ = w.Write([]byte(`{"status_code":0,"data":{"data":[{"id_str":"7722527551360912179","status":4,"title":"每日一吃"}],"user":{"nickname":"SL.乔"}}}`))
		case "/webcast/room/reflow/info/":
			reflowCalls.Add(1)
			_, _ = w.Write([]byte(`{"status_code":10033,"data":{"message":"forbidden"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	withMockDouyinEndpoints(t, srv.URL)

	c := newTestDouyinClient()
	c.cacheRoomID("646421726887", "7722527551360912179")

	bundle, err := c.resolveRoom("646421726887", false, true)
	if err != nil {
		t.Fatalf("cached 10033 should fall back to web/enter, got: %v", err)
	}
	if bundle.Room.Title != "每日一吃" || bundle.Room.Owner.Nickname != "SL.乔" {
		t.Errorf("unexpected bundle: %+v", bundle)
	}
	if reflowCalls.Load() != 1 {
		t.Errorf("must not hit reflow twice for same failed internalID, got %d", reflowCalls.Load())
	}
	if got := c.lookupRoomID("646421726887"); got != "" {
		t.Errorf("failed reflow internalID must not be re-cached, got %q", got)
	}
}

func TestEnrichWithReflow_NilSafe(t *testing.T) {
	c := newTestDouyinClient()
	room, id := c.enrichWithReflow(nil, "")
	if room != nil || id != "" {
		t.Fatalf("expected (nil, \"\"), got (%v, %q)", room, id)
	}
}

func TestResolveRoom_HTMLBareRoomIDFallsBackToReflow(t *testing.T) {
	var reflowCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			http.SetCookie(w, &http.Cookie{Name: "ttwid", Value: "test-ttwid", Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/webcast/room/web/enter/":
			w.WriteHeader(http.StatusOK)
		case "/bare_room":
			_, _ = w.Write([]byte(`<html><script>var data={"roomId":"9876543210123456789"};</script></html>`))
		case "/webcast/room/reflow/info/":
			reflowCalls.Add(1)
			_, _ = w.Write([]byte(`{"status_code":0,"data":{"room":{"id_str":"9876543210123456789","status":2,"title":"旧布局房间","owner":{"nickname":"旧主播"},"stream_url":{"flv_pull_url":{"FULL_HD1":"https://stream/legacy.flv"}}}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	withMockDouyinEndpoints(t, srv.URL)

	c := newTestDouyinClient()
	bundle, err := c.resolveRoom("bare_room", false, true)
	if err != nil {
		t.Fatalf("bare roomId fallback failed: %v", err)
	}
	if reflowCalls.Load() != 1 || bundle.Room.Title != "旧布局房间" || bundle.Room.Owner.Nickname != "旧主播" {
		t.Fatalf("unexpected bare roomId result: calls=%d room=%+v", reflowCalls.Load(), bundle.Room)
	}
}

func TestWarmup_FailureBackoffSkipsImmediateRetry(t *testing.T) {
	var homeCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		homeCalls.Add(1)
		// Force immediate transport failure by hijacking and closing the socket.
		hj, ok := w.(http.Hijacker)
		if !ok {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		conn, _, err := hj.Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	defer srv.Close()
	withMockDouyinEndpoints(t, srv.URL)

	c := newTestDouyinClient()
	if err := c.warmup(); err == nil {
		t.Fatal("expected warmup failure")
	}
	callsAfterFirst := homeCalls.Load()
	if callsAfterFirst == 0 {
		t.Fatal("expected at least one warmup attempt")
	}
	if err := c.warmup(); err == nil {
		t.Fatal("expected cached warmup failure during backoff")
	}
	if homeCalls.Load() != callsAfterFirst {
		t.Errorf("expected failure backoff to skip immediate retry: before=%d after=%d", callsAfterFirst, homeCalls.Load())
	}
}

func TestWarmup_MissingTTWIDUsesFailureBackoff(t *testing.T) {
	var homeCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		homeCalls.Add(1)
		w.WriteHeader(http.StatusOK) // 200 但未下发 ttwid
	}))
	defer srv.Close()
	withMockDouyinEndpoints(t, srv.URL)

	c := newTestDouyinClient()
	if err := c.warmup(); err == nil {
		t.Fatal("expected warmup error when ttwid cookie is missing")
	}
	if err := c.warmup(); err == nil {
		t.Fatal("expected cached warmup error during backoff")
	}
	if homeCalls.Load() != 1 {
		t.Errorf("expected 1 homepage attempt during backoff, got %d", homeCalls.Load())
	}
}

func TestResolveRoom_HTMLBareRoomIDReflowErrorNotMaskedAsBlocked(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			http.SetCookie(w, &http.Cookie{Name: "ttwid", Value: "test-ttwid", Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/webcast/room/web/enter/":
			w.WriteHeader(http.StatusOK)
		case "/bare_10033":
			_, _ = w.Write([]byte(`<html><script>var data={"roomId":"9876543210123456789"};</script></html>`))
		case "/webcast/room/reflow/info/":
			_, _ = w.Write([]byte(`{"status_code":10033,"data":{"message":"forbidden"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	withMockDouyinEndpoints(t, srv.URL)

	c := newTestDouyinClient()
	c.SetRoomIDResolver(func(webRID string) (string, error) {
		t.Fatal("must not call resolveBlocked when HTML already yielded a roomId")
		return "", nil
	})
	_, err := c.resolveRoom("bare_10033", false, true)
	if err == nil || !strings.HasPrefix(err.Error(), "FATAL_ERROR:服务异常:") {
		t.Fatalf("expected FATAL_ERROR reflow status error, got %v", err)
	}
}

func TestResolveRoom_WebEnterSkeletonEnrichedByReflow(t *testing.T) {
	var reflowCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			http.SetCookie(w, &http.Cookie{Name: "ttwid", Value: "test-ttwid", Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/webcast/room/web/enter/":
			_, _ = w.Write([]byte(`{"status_code":0,"data":{"data":[{"id_str":"1234567890123456789","status":4,"title":"骨架"}],"user":{"nickname":"主播A"}}}`))
		case "/webcast/room/reflow/info/":
			reflowCalls.Add(1)
			_, _ = w.Write([]byte(`{"status_code":0,"data":{"room":{"id_str":"1234567890123456789","status":2,"title":"连麦直播","owner":{"nickname":"主播A"},"stream_url":{"flv_pull_url":{"FULL_HD1":"https://stream/linkmic.flv"}}}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	withMockDouyinEndpoints(t, srv.URL)

	c := newTestDouyinClient()
	bundle, err := c.resolveRoom("1234567890", false, true)
	if err != nil {
		t.Fatalf("resolveRoom failed: %v", err)
	}
	if reflowCalls.Load() != 1 {
		t.Errorf("expected 1 reflow enrichment call, got %d", reflowCalls.Load())
	}
	if bundle.Room.Status != 2 || bundle.Room.Title != "连麦直播" {
		t.Errorf("expected reflow room to replace skeleton, got %+v", bundle.Room)
	}
}

func TestResolveRoom_WebEnterEmptyFallsBackToHTMLRoomInfo(t *testing.T) {
	var reflowCalls atomic.Int32
	stateJSON := `{"state":{"roomStore":{"roomInfo":{"room":{"id_str":"7722527551360912179","status":4,"title":"每日一\"吃\" \\\\ test http:\/\/x"},"anchor":{"nickname":"HTML主播","avatar_thumb":{"url_list":["https://img/html.png"]}}}}}}`
	htmlBody := escapedStateHTML(stateJSON)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			http.SetCookie(w, &http.Cookie{Name: "ttwid", Value: "test-ttwid", Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/webcast/room/web/enter/":
			w.WriteHeader(http.StatusOK) // 空 body
		case "/646421726887":
			_, _ = w.Write([]byte(htmlBody))
		case "/webcast/room/reflow/info/":
			reflowCalls.Add(1)
			_, _ = w.Write([]byte(`{"status_code":10033,"data":{"message":"forbidden"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	withMockDouyinEndpoints(t, srv.URL)

	c := newTestDouyinClient()
	bundle, err := c.resolveRoom("646421726887", false, true)
	if err != nil {
		t.Fatalf("HTML fallback failed: %v", err)
	}
	if bundle.Room.Owner.Nickname != "HTML主播" {
		t.Errorf("expected anchor fallback nickname, got %q", bundle.Room.Owner.Nickname)
	}
	if wantTitle := `每日一"吃" \\ test http://x`; bundle.Room.Title != wantTitle {
		t.Errorf("title unescape mismatch: got %q, want %q", bundle.Room.Title, wantTitle)
	}
	if reflowCalls.Load() != 1 {
		t.Errorf("expected 1 soft reflow call from HTML fallback, got %d", reflowCalls.Load())
	}
}

func TestResolveRoom_HTMLEmptyRoomRoutesToResolveBlocked(t *testing.T) {
	var resolverCalled atomic.Bool
	htmlBody := escapedStateHTML(`{"state":{"roomStore":{"roomInfo":{}}}}`)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			http.SetCookie(w, &http.Cookie{Name: "ttwid", Value: "test-ttwid", Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/webcast/room/web/enter/":
			w.WriteHeader(http.StatusOK)
		case "/gov_room":
			_, _ = w.Write([]byte(htmlBody))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	withMockDouyinEndpoints(t, srv.URL)

	c := newTestDouyinClient()
	c.SetRoomIDResolver(func(webRID string) (string, error) {
		resolverCalled.Store(true)
		return "", ErrCaptchaOffline
	})

	_, err := c.resolveRoom("gov_room", false, true)
	if !resolverCalled.Load() {
		t.Fatal("expected resolveBlocked to invoke roomIDResolver when HTML has no room")
	}
	if err != ErrRoomOffline {
		t.Fatalf("expected ErrRoomOffline, got %v", err)
	}
}

func TestRoomFromInternalID_WrapsReflowStatusAsFatal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status_code":10033,"data":{"message":"forbidden"}}`))
	}))
	defer srv.Close()
	withMockDouyinEndpoints(t, srv.URL)

	c := newTestDouyinClient()
	_, err := c.roomFromInternalID("646421726887", "7722527551360912179")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.HasPrefix(err.Error(), "FATAL_ERROR:服务异常:") {
		t.Fatalf("expected FATAL_ERROR prefix preserved, got %q", err.Error())
	}
}
