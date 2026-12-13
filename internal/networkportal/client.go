// Package networkportal implements the Southeast University campus gateway protocol.
package networkportal

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	portalOrigin  = "https://w.seu.edu.cn"
	portalAPI     = portalOrigin + ":804/eportal/portal/"
	portalAddress = "w.seu.edu.cn:804"
	userAgent     = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36"
	responseLimit = 256 * 1024
)

type TemporaryError string

func (e TemporaryError) Error() string { return string(e) }

// ErrAlreadyOnline indicates an existing session without a new credential check.
var ErrAlreadyOnline = errors.New("campus portal reports an existing login")

type Client struct {
	http         *http.Client
	sourceIPv4   func(context.Context) (string, error)
	hardwareAddr string
}

func New() Client { return newClient(nil, localIPv4, "") }

func newClient(dial func(context.Context, string, string) (net.Conn, error), source func(context.Context) (string, error), hardware string) Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DisableKeepAlives = true
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}}
	transport.ForceAttemptHTTP2 = false
	if dial != nil {
		transport.DialContext = dial
	}
	return Client{http: &http.Client{Transport: transport, Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		sourceIPv4: source, hardwareAddr: hardware}
}

func (c Client) Online(ctx context.Context) bool {
	for _, probe := range []struct {
		url    string
		status int
	}{{"https://connectivitycheck.gstatic.com/generate_204", 204}, {"https://www.baidu.com/", 200}} {
		probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		request, _ := http.NewRequestWithContext(probeCtx, http.MethodGet, probe.url, nil)
		response, err := c.http.Do(request)
		ok := err == nil && response.StatusCode == probe.status
		if response != nil {
			response.Body.Close()
		}
		cancel()
		if ok {
			return true
		}
		if ctx.Err() != nil {
			return false
		}
	}
	return false
}

func (c Client) Probe(ctx context.Context) (int, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, portalAPI, nil)
	if err != nil {
		return 0, err
	}
	request.Header.Set("User-Agent", userAgent)
	response, err := c.http.Do(request)
	if err != nil {
		var verify *tls.CertificateVerificationError
		var roots x509.SystemRootsError
		if errors.As(err, &verify) || errors.As(err, &roots) {
			return 0, errors.New("TLS certificate verification failed")
		}
		return 0, errors.New("no HTTPS response")
	}
	response.Body.Close()
	return response.StatusCode, nil
}

func (c Client) request(ctx context.Context, endpoint string, fields url.Values) (map[string]any, error) {
	fields.Set("callback", "dr1005")
	fields.Set("v", strconv.Itoa(500+rand.Intn(10000)))
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, portalAPI+endpoint+"?"+fields.Encode(), nil)
	request.Header.Set("Referer", portalOrigin+"/")
	request.Header.Set("User-Agent", userAgent)
	if endpoint == "online_list" {
		request.Header.Set("Cache-Control", "no-cache")
	}
	response, err := c.http.Do(request)
	if err != nil {
		var verify *tls.CertificateVerificationError
		var roots x509.SystemRootsError
		if errors.As(err, &verify) || errors.As(err, &roots) {
			return nil, errors.New("campus portal certificate verification failed")
		}
		return nil, TemporaryError("campus portal connection failed")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		message := fmt.Sprintf("campus portal returned HTTP %d", response.StatusCode)
		if response.StatusCode == http.StatusRequestTimeout || response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500 {
			return nil, TemporaryError(message)
		}
		return nil, errors.New(message)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, responseLimit+1))
	if err != nil {
		return nil, TemporaryError("campus portal response could not be read")
	}
	if len(body) > responseLimit {
		return nil, errors.New("campus portal response exceeded its size limit")
	}
	body = bytes.TrimSpace(bytes.TrimSuffix(bytes.TrimSpace(body), []byte(";")))
	payload, prefix := bytes.CutPrefix(body, []byte("dr1005("))
	payload, suffix := bytes.CutSuffix(payload, []byte(")"))
	var result map[string]any
	if !prefix || !suffix || json.Unmarshal(payload, &result) != nil || result == nil {
		return nil, errors.New("unexpected campus portal response")
	}
	return result, nil
}

func (c Client) session(ctx context.Context) (map[string]any, url.Values, error) {
	ip, err := c.sourceIPv4(ctx)
	if err != nil {
		return nil, nil, err
	}
	fields := url.Values{"program_index": {""}, "page_index": {""}, "wlan_vlan_id": {"0"}, "wlan_user_ip": {ip}, "wlan_user_ipv6": {""}, "wlan_user_ssid": {""}, "wlan_user_areaid": {""}, "wlan_ac_ip": {""}, "wlan_ap_mac": {""}, "gw_id": {""}, "jsVersion": {"4.X"}, "lang": {"en"}}
	reply, err := c.request(ctx, "page/loadConfig", fields)
	if err != nil {
		return nil, nil, err
	}
	config, ok := reply["data"].(map[string]any)
	if fmt.Sprint(reply["code"]) != "1" || !ok || fmt.Sprint(config["login_method"]) != "1" {
		return nil, nil, errors.New("campus portal did not return a supported login configuration")
	}
	session := url.Values{"login_method": {"1"}, "wlan_user_ip": {ip}, "wlan_user_ipv6": {""}, "wlan_user_mac": {"000000000000"}, "wlan_vlan_id": {"0"}, "wlan_ac_ip": {""}, "wlan_ac_name": {""}, "jsVersion": {"4.5.1"}}
	for _, key := range []string{"program_index", "page_index"} {
		switch value := config[key].(type) {
		case string, float64:
			session.Set(key, fmt.Sprint(value))
		default:
			return nil, nil, errors.New("campus portal configuration is incomplete")
		}
	}
	return config, session, nil
}

func (c Client) Login(ctx context.Context, username, password string) error {
	config, fields, err := c.session(ctx)
	if err != nil {
		return err
	}
	if value := config["captcha_enable"]; value != nil && fmt.Sprint(value) != "0" {
		return errors.New("campus portal requires a different login flow")
	}
	if fmt.Sprint(config["account_prefix"]) == "1" {
		username = ",0," + username
	}
	encoded := "0"
	if fmt.Sprint(config["no_filter_accandpwd"]) == "1" {
		encoded = "1"
		username = base64.StdEncoding.EncodeToString([]byte(username))
		password = base64.StdEncoding.EncodeToString([]byte(password))
	}
	for key, value := range map[string]string{"is_base64encode": encoded, "user_account": username, "user_password": password, "authex_enable": "", "uuid": "", "terminal_type": "1", "lang": "en", "user_agent": userAgent, "enable_r3": portalValue(config, "enable_r3", "0"), "mac_type": "0", "rcn": "", "operate": "portal_login", "business_type": "0"} {
		fields.Set(key, value)
	}
	reply, err := c.request(ctx, "login", fields)
	if err != nil {
		return err
	}
	message := strings.ToLower(fmt.Sprint(reply["msg"]))
	for _, online := range []string{"already online", "already logged in", "已在线", "已登录"} {
		if strings.Contains(message, online) {
			return ErrAlreadyOnline
		}
	}
	if accepted(reply) {
		return nil
	}
	return errors.New("campus portal rejected the login; check your account and password")
}

func (c Client) Logout(ctx context.Context) error {
	config, fields, err := c.session(ctx)
	if err != nil {
		return err
	}
	fields.Set("user_account", "drcom")
	fields.Set("user_password", "123")
	fields.Set("ac_logout", portalValue(config, "ac_logout", "0"))
	fields.Set("register_mode", portalValue(config, "register_mode", "0"))
	reply, err := c.request(ctx, "logout", fields)
	if err != nil {
		return err
	}
	if !accepted(reply) {
		return errors.New("campus portal rejected the logout")
	}
	return nil
}

func portalValue(config map[string]any, key, fallback string) string {
	switch value := config[key].(type) {
	case string, float64:
		return fmt.Sprint(value)
	default:
		return fallback
	}
}
func accepted(reply map[string]any) bool {
	result := fmt.Sprint(reply["result"])
	return result == "1" || result == "ok"
}
