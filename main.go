package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"strings"
	"time"
)

type ProbeResult struct {
	URL         string   `json:"url"`
	Host        string   `json:"host"`
	ResolvedIPs []string `json:"resolved_ips,omitempty"`
	DNSMillis   int64    `json:"dns_ms,omitempty"`
	HTTPStatus  int      `json:"http_status,omitempty"`
	HTTPMillis  int64    `json:"http_ms,omitempty"`
	TotalMillis int64    `json:"total_ms"`
	Error       string   `json:"error,omitempty"`
	WhenUTC     string   `json:"when_utc"`
}

func main() {
	role := getenv("ROLE", "client")
	port := getenv("PORT", "8080")

	mux := http.NewServeMux()

	if role == "upstream" {
		mux.HandleFunc("/ping", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprintln(w, "pong")
		})
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprintln(w, "upstream ok")
		})
	} else {
		outgoing := splitCSV(getenv("OUTGOING_URLS",
			// 1) short name (will use search path)
			"http://upstream:8080/ping,"+
				// 2) 4-dot FQDN (ndots=5 triggers search suffix tries FIRST)
				"http://upstream.ndots-demo.svc.cluster.local:8080/ping,"+
				// 3) absolute FQDN via trailing dot (skips search list)
				"http://upstream.ndots-demo.svc.cluster.local.:8080/ping",
		))
		timeout := parseDuration(getenv("HTTP_TIMEOUT", "3s"))

		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"role":          "client",
				"outgoing_urls": outgoing,
				"hint": "Hit /probe. With ndots=5, a 4-dot name without trailing dot will try search suffixes first.",
			})
		})

		mux.HandleFunc("/probe", func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), timeout)
			defer cancel()

			results := make([]ProbeResult, 0, len(outgoing))
			for _, raw := range outgoing {
				results = append(results, probeOne(ctx, raw, timeout))
			}

			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
		})
	}

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	log.Printf("starting role=%s on :%s", role, port)
	log.Fatal(srv.ListenAndServe())
}

func probeOne(ctx context.Context, raw string, timeout time.Duration) ProbeResult {
	start := time.Now().UTC()
	res := ProbeResult{URL: raw, WhenUTC: start.Format(time.RFC3339Nano)}

	u, err := url.Parse(raw)
	if err != nil {
		res.Error = "bad url: " + err.Error()
		res.TotalMillis = sinceMs(start)
		return res
	}

	host := u.Host
	hostname := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		hostname = h
	}
	res.Host = hostname

	var dnsStart time.Time
	trace := &httptrace.ClientTrace{
		DNSStart: func(httptrace.DNSStartInfo) { dnsStart = time.Now().UTC() },
		DNSDone: func(info httptrace.DNSDoneInfo) {
			if !dnsStart.IsZero() {
				res.DNSMillis = sinceMs(dnsStart)
			}
			if info.Err != nil {
				res.Error = "dns: " + info.Err.Error()
				return
			}
			for _, a := range info.Addrs {
				res.ResolvedIPs = append(res.ResolvedIPs, a.IP.String())
			}
		},
	}

	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodGet, raw, nil)
	if err != nil {
		res.Error = "req: " + err.Error()
		res.TotalMillis = sinceMs(start)
		return res
	}

	client := &http.Client{Timeout: timeout}

	httpStart := time.Now().UTC()
	resp, err := client.Do(req)
	res.HTTPMillis = sinceMs(httpStart)

	if err != nil {
		if res.Error == "" {
			res.Error = "http: " + err.Error()
		}
		res.TotalMillis = sinceMs(start)
		return res
	}
	defer resp.Body.Close()

	res.HTTPStatus = resp.StatusCode
	res.TotalMillis = sinceMs(start)
	return res
}

func getenv(k, def string) string {
	v := strings.TrimSpace(os.Getenv(k))
	if v == "" {
		return def
	}
	return v
}

func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parseDuration(s string) time.Duration {
	d, err := time.ParseDuration(s)
	if err != nil {
		return 3 * time.Second
	}
	return d
}

func sinceMs(t time.Time) int64 {
	return int64(time.Since(t).Milliseconds())
}
