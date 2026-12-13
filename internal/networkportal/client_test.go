package networkportal

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

type testTransport func(*http.Request) (*http.Response, error)

func (f testTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestLoginFollowsCampusProtocolWithoutLoggingCredentials(t *testing.T) {
	c := New()
	c.sourceIPv4 = func(context.Context) (string, error) { return "192.0.2.10", nil }
	loginBody := `dr1005({"result":"1"});`
	c.http.Transport = testTransport(func(r *http.Request) (*http.Response, error) {
		fields := r.URL.Query()
		if r.URL.Scheme != "https" || r.URL.Host != portalAddress || fields.Get("wlan_user_ip") != "192.0.2.10" {
			t.Fatal("unexpected portal request")
		}
		var body string
		switch r.URL.Path {
		case "/eportal/portal/page/loadConfig":
			if fields.Has("user_password") {
				t.Fatal("config request included password")
			}
			body = `dr1005({"code":1,"data":{"login_method":"1","program_index":"1","page_index":"2"}})`
		case "/eportal/portal/login":
			if fields.Get("user_password") != "example & secret" {
				t.Fatal("credential did not round trip")
			}
			body = loginBody
		default:
			t.Fatalf("unexpected endpoint %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	if err := c.Login(context.Background(), "account", "example & secret"); err != nil {
		t.Fatal(err)
	}
	loginBody = `dr1005({"result":"1","msg":"already online"});`
	if err := c.Login(context.Background(), "account", "example & secret"); !errors.Is(err, ErrAlreadyOnline) {
		t.Fatalf("existing session error = %v, want %v", err, ErrAlreadyOnline)
	}
}

func TestRequestRejectsRedirectAndSanitizesErrors(t *testing.T) {
	c := New()
	c.http.Transport = testTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != portalAddress {
			t.Fatal("request followed redirect")
		}
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://example.invalid"}}, Body: http.NoBody}, nil
	})
	_, err := c.request(context.Background(), "login", url.Values{"user_password": {"secret"}})
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("unsafe redirect error: %v", err)
	}
	c.http.Transport = testTransport(func(*http.Request) (*http.Response, error) { return nil, errors.New("secret transport url") })
	_, err = c.request(context.Background(), "login", url.Values{"user_password": {"secret"}})
	var temporary TemporaryError
	if !errors.As(err, &temporary) || strings.Contains(err.Error(), "secret") {
		t.Fatalf("unsafe transport error: %v", err)
	}
	c.http.Transport = testTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusTooManyRequests, Body: http.NoBody}, nil
	})
	_, err = c.request(context.Background(), "login", url.Values{"user_password": {"secret"}})
	if !errors.As(err, &temporary) {
		t.Fatalf("rate limit should be retryable: %v", err)
	}
	c.http.Transport = testTransport(func(*http.Request) (*http.Response, error) {
		return nil, &tls.CertificateVerificationError{Err: errors.New("secret tls detail")}
	})
	_, err = c.request(context.Background(), "login", url.Values{"user_password": {"secret"}})
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("unsafe TLS error: %v", err)
	}
}

func TestCampusOnlineMatchesSelectedIPv4(t *testing.T) {
	c := New()
	c.sourceIPv4 = func(context.Context) (string, error) { return "192.0.2.10", nil }
	c.hardwareAddr = "02:00:00:00:00:0a"
	c.http.Transport = testTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/eportal/portal/online_list" || r.URL.Query().Get("wlan_user_mac") != "02000000000a" {
			t.Fatal("unexpected online query")
		}
		body := `dr1005({"result":1,"list":[{"online_ip":"192.0.2.20"},{"online_ip":"192.0.2.10"}]})`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	online, err := c.CampusOnline(context.Background())
	if err != nil || !online {
		t.Fatalf("online=%v err=%v", online, err)
	}
}

func TestTransportDisablesHTTP2(t *testing.T) {
	transport := New().http.Transport.(*http.Transport)
	if transport.ForceAttemptHTTP2 || transport.TLSClientConfig.NextProtos[0] != "http/1.1" {
		t.Fatal("legacy credential transport is not restricted to HTTP/1.1")
	}
}
