// Package campussession establishes isolated first-party portal sessions from
// an actively imported JAAuthCookie. It never submits passwords or consent.
package campussession

import (
	"context"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/auth"
	"github.com/yingyx/sjtu-bridge/internal/providers/sso"
	"github.com/yingyx/sjtu-bridge/internal/transport"
)

type HTTP interface {
	Get(context.Context, *url.URL, http.Header) (transport.Reply, error)
	Post(context.Context, *url.URL, http.Header, []byte) (transport.Reply, error)
}
type Service struct {
	Host, Start  string
	Portal, Auth HTTP
}
type Session struct {
	service   Service
	jar       http.CookieJar
	userAgent string
}

func AuthAllowed(u *url.URL) bool {
	if !transport.ExactHTTPS(u, "jaccount.sjtu.edu.cn") {
		return false
	}
	q, ok := sso.Values(u, 6)
	if !ok {
		return false
	}
	switch u.Path {
	case "/oauth2/authorize":
		if q.Get("client_id") != "" {
			if q.Get("client_id") == "9mqzULSXYgUYj5fPOpyL" {
				return len(q) == 5 && q.Get("response_type") == "code" && q.Get("scope") == "profile" && q.Get("redirect_uri") == "https://pe.sjtu.edu.cn/oauth2Login" && (q.Get("state") == "7" || q.Get("state") == "8")
			}
			return len(q) == 4 && q.Get("client_id") == "MVJGw8u0bzoMJVbfb4Fk" && q.Get("response_type") == "code" && q.Get("scope") == "essential" && q.Get("redirect_uri") == "http://i.sjtu.edu.cn/jaccountlogin"
		}
		return sso.TicketAuthorize(u)
	case "/jaccount/jalogin":
		if q.Get("sid") != "jaoauth220160718" && q.Get("sid") != "jasjtumail" {
			return false
		}
		if q.Get("returl") == "" || q.Get("se") == "" {
			return false
		}
		for k := range q {
			if k != "sid" && k != "client" && k != "returl" && k != "se" && k != "v" {
				return false
			}
		}
		return true
	}
	return false
}

var mailPreauthAccount = regexp.MustCompile(`^[a-zA-Z0-9_.+@-]{1,256}$`)
var mailPreauthTimestamp = regexp.MustCompile(`^[0-9]{13}$`)
var mailPreauthHMAC = regexp.MustCompile(`^[a-fA-F0-9]{40}$`)

func portalLoginAllowed(u *url.URL, host string) bool {
	if !transport.ExactHTTPS(u, host) {
		return false
	}
	q, ok := sso.Values(u, 5)
	if !ok {
		return false
	}
	if host == "mail.sjtu.edu.cn" && (u.Path == "/service/preauth" || u.Path == "/service/preauth/") {
		if len(q) != 5 {
			return false
		}
		for k := range q {
			if k != "account" && k != "by" && k != "expires" && k != "timestamp" && k != "preauth" {
				return false
			}
		}
		return q.Get("by") == "name" && q.Get("expires") == "0" && mailPreauthAccount.MatchString(q.Get("account")) && mailPreauthTimestamp.MatchString(q.Get("timestamp")) && mailPreauthHMAC.MatchString(q.Get("preauth"))
	}
	if len(q) > 2 {
		return false
	}
	for k := range q {
		if k != "code" && k != "state" && k != "jatkt" {
			return false
		}
	}
	if host == "i.sjtu.edu.cn" {
		return u.Path == "/jaccountlogin" || (u.Path == "/xtgl/index_initMenu.html" && len(q) == 0)
	}
	if host == "pe.sjtu.edu.cn" {
		if u.Path == "/oauth2Login" {
			state := q.Get("state")
			return len(q) >= 1 && q.Get("code") != "" && q.Get("jatkt") == "" && (state == "" || state == "7" || state == "8")
		}
		return len(q) == 0 && (u.Path == "/login" || u.Path == "/index" || u.Path == "/phone" || u.Path == "/phone/")
	}
	if host == "mail.sjtu.edu.cn" {
		if u.Path == "/zimbra/jaccount/login.jsp" {
			return len(q) == 1 && q.Get("jatkt") != ""
		}
		return u.Path == "/jaccount/login.jsp" || (u.Path == "/" && len(q) == 0)
	}
	return false
}
func LoginAllowed(u *url.URL, host string) bool { return portalLoginAllowed(u, host) }

// Authentication destinations remain bound to the originating portal even
// though the shared transport recognizes several first-party OAuth clients.
func portalAuthAllowed(u *url.URL, host string) bool {
	if !AuthAllowed(u) {
		return false
	}
	q := u.Query()
	if client := q.Get("client_id"); client != "" {
		return (host == "i.sjtu.edu.cn" && client == "MVJGw8u0bzoMJVbfb4Fk") || (host == "pe.sjtu.edu.cn" && client == "9mqzULSXYgUYj5fPOpyL")
	}
	if u.Path == "/jaccount/jalogin" {
		if host == "mail.sjtu.edu.cn" {
			return q.Get("sid") == "jasjtumail"
		}
		return (host == "i.sjtu.edu.cn" || host == "pe.sjtu.edu.cn") && q.Get("sid") == "jaoauth220160718"
	}
	return host == "i.sjtu.edu.cn" || host == "pe.sjtu.edu.cn"
}
func (s Service) Login(ctx context.Context, secret []byte) (result *Session, failure error) {
	stage := "portal_start"
	defer func() {
		var ce *contracts.Error
		if s.Host == "pe.sjtu.edu.cn" && errors.As(failure, &ce) && (ce.Code == "AUTH_REQUIRED" || ce.Code == "AUTH_EXPIRED") {
			copy := *ce
			copy.Message += " (stage=" + stage + ")"
			failure = &copy
		}
	}()
	credential, e := auth.ParseCampusCredential(secret)
	if e != nil {
		return nil, e
	}
	jar, _ := cookiejar.New(nil)
	session := &Session{service: s, jar: jar, userAgent: credential.UserAgent}
	u, e := url.Parse(s.Start)
	if e != nil || !portalLoginAllowed(u, s.Host) {
		return nil, contracts.Fail("PERMISSION_DENIED", "Unsupported portal login")
	}
	budget := sso.Budget{Limit: transport.MaxBody}
	peOAuthStarted, peCallbackProcessed := false, false
	for hop := 0; hop < 8; hop++ {
		if s.Host == "pe.sjtu.edu.cn" {
			switch u.Path {
			case "/login":
				stage = "pe_start"
			case "/oauth2/authorize":
				stage = "oauth_authorize"
			case "/jaccount/jalogin":
				stage = "sign_in"
			case "/oauth2Login":
				stage = "pe_callback"
			case "/index", "/phone", "/phone/":
				stage = "pe_landing"
			default:
				stage = "unreviewed_step"
			}
		}
		client := s.Portal
		isAuth := u.Host == "jaccount.sjtu.edu.cn"
		if isAuth {
			if !portalAuthAllowed(u, s.Host) {
				return nil, contracts.Fail("AUTH_REQUIRED", "Unsupported authentication step")
			}
			q := u.Query()
			if (s.Host == "mail.sjtu.edu.cn" && (u.Path != "/jaccount/jalogin" || q.Get("sid") != "jasjtumail")) || (s.Host == "i.sjtu.edu.cn" && u.Path == "/jaccount/jalogin" && q.Get("sid") != "jaoauth220160718") {
				return nil, contracts.Fail("AUTH_REQUIRED", "Authentication belongs to a different portal")
			}
			client = s.Auth
			if s.Host == "pe.sjtu.edu.cn" && u.Path == "/oauth2/authorize" {
				peOAuthStarted = true
			}
		} else if !portalLoginAllowed(u, s.Host) {
			return nil, contracts.Fail("AUTH_REQUIRED", "Portal login left the reviewed flow")
		}
		h := session.Header(u)
		h.Set("Accept", "text/html,application/json")
		if isAuth && strings.HasPrefix(u.Path, "/jaccount/") {
			if e = sso.AddRoots(h, u, credential); e != nil {
				return nil, e
			}
		}
		reply, e := client.Get(ctx, u, h)
		if e != nil {
			return nil, e
		}
		if !budget.Consume(len(reply.Body)) {
			return nil, contracts.Fail("RESPONSE_TOO_LARGE", "SSO exceeded response budget")
		}
		if e = sso.Remember(jar, u, reply.Header); e != nil {
			return nil, e
		}
		if s.Host == "pe.sjtu.edu.cn" && u.Host == s.Host && u.Path == "/oauth2Login" && reply.Status >= 200 && reply.Status < 400 {
			peCallbackProcessed = true
		}
		if reply.Status >= 300 && reply.Status < 400 {
			next, e := sso.Redirect(reply, u)
			if e != nil {
				return nil, e
			}
			// Known first-party applications advertise HTTP callbacks. Send tickets
			// only over HTTPS, to the exact reviewed callback; never contact HTTP.
			if next.Scheme == "http" && next.Host == s.Host {
				next.Scheme = "https"
			}
			if !((next.Host == "jaccount.sjtu.edu.cn" && portalAuthAllowed(next, s.Host)) || portalLoginAllowed(next, s.Host)) {
				// The reviewed PE callback may choose its mobile UI with a browser
				// fragment or UI-only query. Do not request those destinations. The
				// provider must prove identity with the fixed own-profile endpoint.
				if s.Host == "pe.sjtu.edu.cn" && u.Host == s.Host && u.Path == "/oauth2Login" && u.Query().Get("code") != "" && session.Cookie("JSESSIONID") != "" && (next.Path == "/phone" || next.Path == "/phone/") {
					origin := *next
					origin.Fragment = ""
					origin.RawQuery = ""
					if transport.ExactHTTPS(&origin, s.Host) {
						return session, nil
					}
				}
				// A completed teaching OAuth callback may redirect to a UI that is
				// unnecessary for this API client. Never request that unreviewed UI;
				// use only the fixed business endpoint to independently prove identity.
				if s.Host == "i.sjtu.edu.cn" && u.Host == s.Host && u.Path == "/jaccountlogin" && u.Query().Get("code") != "" && transport.ExactHTTPS(next, s.Host) && next.RawQuery == "" && session.Cookie("JSESSIONID") != "" {
					return session, nil
				}
				// Zimbra's ticket callback establishes the portal token before its
				// browser UI redirect. The fixed GetInfo SOAP call proves identity;
				// neither the UI location nor token presence alone proves it.
				if s.Host == "mail.sjtu.edu.cn" && u.Host == s.Host && ((u.Path == "/zimbra/jaccount/login.jsp" && u.Query().Get("jatkt") != "") || u.Path == "/service/preauth" || u.Path == "/service/preauth/") && transport.ExactHTTPS(next, s.Host) && next.RawQuery == "" && session.Cookie("ZM_AUTH_TOKEN") != "" {
					return session, nil
				}
				return nil, contracts.Fail("AUTH_REQUIRED", "Redirect outside reviewed portal flow")
			}
			u = next
			continue
		}
		if e := transport.Status(reply.Status); e != nil {
			return nil, e
		}
		if isAuth {
			// Classify known interactive pages without exposing HTML, URLs,
			// device details or tokens. Never submit their forms.
			page := strings.ToLower(string(reply.Body))
			if strings.Contains(page, "two-step verification") || strings.Contains(page, "二次验证") || strings.Contains(page, "您需要完成验证") {
				return nil, contracts.Fail("AUTH_REQUIRED", "jAccount requires additional verification; complete it in your browser on the same network, then import fresh session values")
			}
			if strings.Contains(page, `name="user"`) || strings.Contains(page, `id="user"`) || strings.Contains(page, `name='user'`) || strings.Contains(page, `id='user'`) {
				return nil, contracts.Fail("AUTH_REQUIRED", "jAccount requires sign-in; sign in to this portal in your browser, then import a fresh JAAuthCookie")
			}
			return nil, contracts.Fail("AUTH_REQUIRED", "Sign in and approve this portal in your browser, then import a fresh JAAuthCookie")
		}
		if s.Host == "pe.sjtu.edu.cn" {
			// The PE login endpoint can return a plain HTML page whose browser
			// code starts OAuth. A successful HTTP response is not a session.
			// Start only the fixed first-party authorization request reviewed in
			// the public phone application; never extract a destination from HTML.
			if !peCallbackProcessed {
				if peOAuthStarted {
					return nil, contracts.Fail("AUTH_REQUIRED", "PE authentication did not complete its callback")
				}
				u, _ = url.Parse("https://jaccount.sjtu.edu.cn/oauth2/authorize?response_type=code&scope=profile&client_id=9mqzULSXYgUYj5fPOpyL&state=8&redirect_uri=https%3A%2F%2Fpe.sjtu.edu.cn%2Foauth2Login")
				peOAuthStarted = true
				continue
			}
			if u.Path == "/login" {
				return nil, contracts.Fail("AUTH_REQUIRED", "PE callback returned to its sign-in page")
			}
		}
		// Landing is not proof of identity. The provider must verify its own
		// authenticated business response before this session yields any records.
		return session, nil
	}
	return nil, contracts.Fail("AUTH_REQUIRED", "Portal exceeded SSO hop limit")
}
func (s *Session) Header(u *url.URL) http.Header {
	return sso.Header(s.jar, u, s.userAgent)
}
func (s *Session) Cookie(name string) string {
	u, _ := url.Parse("https://" + s.service.Host + "/")
	for _, c := range s.jar.Cookies(u) {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}

// Get fetches one provider-reviewed same-origin page without following redirects.
func (s *Session) Get(ctx context.Context, raw string) (transport.Reply, error) {
	u, e := url.Parse(raw)
	if e != nil || !transport.ExactHTTPS(u, s.service.Host) {
		return transport.Reply{}, contracts.Fail("PERMISSION_DENIED", "Portal destination denied")
	}
	r, e := s.service.Portal.Get(ctx, u, s.Header(u))
	if e == nil {
		e = sso.Remember(s.jar, u, r.Header)
	}
	return r, e
}
func (s *Session) Post(ctx context.Context, raw, media string, body []byte) (transport.Reply, error) {
	u, _ := url.Parse(raw)
	if !transport.ExactHTTPS(u, s.service.Host) {
		return transport.Reply{}, contracts.Fail("PERMISSION_DENIED", "Portal destination denied")
	}
	h := s.Header(u)
	h.Set("Content-Type", media)
	h.Set("Accept", "application/json")
	return s.service.Portal.Post(ctx, u, h, body)
}
