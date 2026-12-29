package api

import (
	"errors"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"
)

// The TLS gateway sets Host, not X-Forwarded-* headers. Select exactly one
// origin per installation. A misconfigured HTTPS installation must not
// silently fall back to issuing loopback cookies.
type origin string

var dnsLabel = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

func consoleOrigin() (origin, error) {
	host, configured := os.LookupEnv("DEVOPS_PUBLIC_HOST")
	if !configured {
		return "", nil
	}
	invalid := errors.New("DEVOPS_PUBLIC_HOST must be a lower-case DNS name without a scheme or port")
	if len(host) > 253 || !strings.Contains(host, ".") || strings.Trim(host, ".0123456789") == "" {
		return "", invalid
	}
	for _, label := range strings.Split(host, ".") {
		if !dnsLabel.MatchString(label) {
			return "", invalid
		}
	}
	return origin(host), nil
}

func (o origin) allows(r *http.Request) bool {
	if o != "" {
		if r.Host == "localhost" && r.Method == "GET" && (r.URL.Path == "/livez" || r.URL.Path == "/readyz") {
			return true
		}
		return r.Host == string(o) && (r.Header.Get("Origin") == "" || r.Header.Get("Origin") == "https://"+string(o))
	}
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}
