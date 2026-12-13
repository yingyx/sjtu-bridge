package campussession

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/yingyx/sjtu-bridge/contracts"
)

func TestPEOAuthIsBoundToItsFirstPartyClient(t *testing.T) {
	const start = "https://pe.sjtu.edu.cn/login"
	const authorize = "https://jaccount.sjtu.edu.cn/oauth2/authorize?response_type=code&scope=profile&client_id=9mqzULSXYgUYj5fPOpyL&redirect_uri=https%3A%2F%2Fpe.sjtu.edu.cn%2Foauth2Login&state=7"
	const login = "https://jaccount.sjtu.edu.cn/jaccount/jalogin?sid=jaoauth220160718&returl=synthetic&se=synthetic"
	f := &scripted{t: t, steps: []step{{host: "pe.sjtu.edu.cn", path: "/login", status: 302, location: authorize}, {host: "jaccount.sjtu.edu.cn", path: "/oauth2/authorize", status: 302, location: login}, {host: "jaccount.sjtu.edu.cn", path: "/jaccount/jalogin", status: 302, location: "https://pe.sjtu.edu.cn/oauth2Login?code=synthetic&state=7", auth: true}, {host: "pe.sjtu.edu.cn", path: "/oauth2Login", status: 302, location: "/index", cookie: "JSESSIONID=SYNTHETIC_PORTAL; Secure; Path=/"}, {host: "pe.sjtu.edu.cn", path: "/index", status: 200}}}
	s, e := (Service{Host: "pe.sjtu.edu.cn", Start: start, Portal: f, Auth: f}).Login(context.Background(), []byte("SYNTHETIC_COOKIE"))
	if e != nil || f.calls != 5 || s.Cookie("JSESSIONID") != "SYNTHETIC_PORTAL" {
		t.Fatal(e, f.calls)
	}
	for _, target := range []string{strings.Replace(authorize, "scope=profile", "scope=profile+write", 1), strings.Replace(authorize, "https%3A%2F%2Fpe.sjtu.edu.cn%2Foauth2Login", "https%3A%2F%2Fevil.example%2Fcallback", 1), strings.Replace(authorize, "9mqzULSXYgUYj5fPOpyL", "MVJGw8u0bzoMJVbfb4Fk", 1), "https://jaccount.sjtu.edu.cn/jaccount/jalogin?sid=jasjtumail&returl=synthetic&se=synthetic"} {
		f := &scripted{t: t, steps: []step{{host: "pe.sjtu.edu.cn", path: "/login", status: 302, location: target}}}
		if _, e := (Service{Host: "pe.sjtu.edu.cn", Start: start, Portal: f, Auth: f}).Login(context.Background(), []byte("SYNTHETIC_COOKIE")); e == nil || f.calls != 1 {
			t.Fatal("unreviewed flow accepted")
		}
	}
	// Adding PE to the shared transport must not let teaching authorize PE.
	f = &scripted{t: t, steps: []step{{host: "i.sjtu.edu.cn", path: "/jaccountlogin", status: 302, location: authorize}}}
	if _, e := (Service{Host: "i.sjtu.edu.cn", Start: "https://i.sjtu.edu.cn/jaccountlogin", Portal: f, Auth: f}).Login(context.Background(), []byte("SYNTHETIC_COOKIE")); e == nil || f.calls != 1 {
		t.Fatal("teaching accepted PE client")
	}
	for _, raw := range []string{"https://pe.sjtu.edu.cn/oauth2Login?code=synthetic&state=unknown", "https://pe.sjtu.edu.cn/oauth2Login?jatkt=synthetic", "https://pe.sjtu.edu.cn/oauth2Login?code=synthetic&state=8&extra=synthetic"} {
		u, _ := url.Parse(raw)
		if LoginAllowed(u, "pe.sjtu.edu.cn") {
			t.Fatal("unreviewed PE callback accepted")
		}
	}
}

func TestPEAuthenticationFailureReportsOnlyFixedStage(t *testing.T) {
	f := &scripted{t: t, steps: []step{{host: "pe.sjtu.edu.cn", path: "/login", status: 302, location: "https://unreviewed.example/private?code=SYNTHETIC_TICKET"}}}
	_, e := (Service{Host: "pe.sjtu.edu.cn", Start: "https://pe.sjtu.edu.cn/login", Portal: f, Auth: f}).Login(context.Background(), []byte("SYNTHETIC_COOKIE"))
	var ce *contracts.Error
	if !errors.As(e, &ce) || ce.Code != "AUTH_REQUIRED" || !strings.Contains(ce.Message, "stage=pe_start") || strings.Contains(ce.Message, "SYNTHETIC") || strings.Contains(ce.Message, "unreviewed.example") {
		t.Fatal("expected bounded authentication stage", e)
	}
}

func TestPEHTMLLoginStartsOnlyFixedOAuthAndRequiresCallback(t *testing.T) {
	const authorize = "https://jaccount.sjtu.edu.cn/oauth2/authorize?response_type=code&scope=profile&client_id=9mqzULSXYgUYj5fPOpyL&state=8&redirect_uri=https%3A%2F%2Fpe.sjtu.edu.cn%2Foauth2Login"
	const login = "https://jaccount.sjtu.edu.cn/jaccount/jalogin?sid=jaoauth220160718&returl=synthetic&se=synthetic"
	f := &scripted{t: t, steps: []step{{host: "pe.sjtu.edu.cn", path: "/login", status: 200, cookie: "JSESSIONID=SYNTHETIC_SESSION; Path=/; Secure"}, {host: "jaccount.sjtu.edu.cn", path: "/oauth2/authorize", status: 302, location: login}, {host: "jaccount.sjtu.edu.cn", path: "/jaccount/jalogin", status: 302, location: "https://pe.sjtu.edu.cn/oauth2Login?code=synthetic&state=8", auth: true}, {host: "pe.sjtu.edu.cn", path: "/oauth2Login", status: 302, location: "/index"}, {host: "pe.sjtu.edu.cn", path: "/index", status: 200}}}
	u, _ := url.Parse(authorize)
	if !AuthAllowed(u) {
		t.Fatal("fixed PE source authorization unexpectedly denied")
	}
	session, e := (Service{Host: "pe.sjtu.edu.cn", Start: "https://pe.sjtu.edu.cn/login", Portal: f, Auth: f}).Login(context.Background(), []byte("SYNTHETIC_COOKIE"))
	if e != nil || session == nil || f.calls != 5 {
		t.Fatal("fixed PE OAuth did not complete", e)
	}
	// A second plain login page at the authorization server must fail without
	// treating the initialized PE session cookie as identity proof.
	f = &scripted{t: t, steps: []step{{host: "pe.sjtu.edu.cn", path: "/login", status: 200}, {host: "jaccount.sjtu.edu.cn", path: "/oauth2/authorize", status: 200}}}
	if _, e = (Service{Host: "pe.sjtu.edu.cn", Start: "https://pe.sjtu.edu.cn/login", Portal: f, Auth: f}).Login(context.Background(), []byte("SYNTHETIC_COOKIE")); e == nil || f.calls != 2 {
		t.Fatal("HTML login page accepted as completed PE authentication")
	}
}

func TestPECallbackAcceptsOnlyReviewedMobileUI(t *testing.T) {
	for _, landing := range []string{"/phone", "/phone/", "/phone?ui=synthetic#/index"} {
		steps := []step{{host: "pe.sjtu.edu.cn", path: "/login", status: 302, location: "https://pe.sjtu.edu.cn/oauth2Login?code=synthetic&state=8"}, {host: "pe.sjtu.edu.cn", path: "/oauth2Login", status: 302, location: landing, cookie: "JSESSIONID=SYNTHETIC_SESSION; Path=/; Secure"}}
		if !strings.Contains(landing, "?") {
			steps = append(steps, step{host: "pe.sjtu.edu.cn", path: landing, status: 200})
		}
		f := &scripted{t: t, steps: steps}
		session, e := (Service{Host: "pe.sjtu.edu.cn", Start: "https://pe.sjtu.edu.cn/login", Portal: f, Auth: f}).Login(context.Background(), []byte("SYNTHETIC_COOKIE"))
		if e != nil || session == nil || f.calls != len(steps) {
			t.Fatal(landing, e, f.calls)
		}
	}
}
