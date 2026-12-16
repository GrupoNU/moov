package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/GrupoNU/moov/internal/metrics"
)

// INFRA-8 (security audit 2026-12-15): /metrics was unauthenticated and
// reachable from every network moovd joins — Mailcow's ~20 containers
// included. With MOOV_METRICS_TOKEN set it demands that bearer token;
// /healthz stays open (the container healthcheck and any orchestrator need
// it, and it carries nothing but the version).
func TestMetricsRequiresTheTokenWhenOneIsSet(t *testing.T) {
	token := strings.Repeat("k", 40)
	h := handleMetrics(metrics.New(), token)

	for _, tc := range []struct {
		name, header string
		want         int
	}{
		{"no credential", "", http.StatusUnauthorized},
		{"wrong token", "Bearer " + strings.Repeat("x", 40), http.StatusUnauthorized},
		{"basic scheme", "Basic " + token, http.StatusUnauthorized},
		{"the token", "Bearer " + token, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/metrics", nil)
			if tc.header != "" {
				r.Header.Set("Authorization", tc.header)
			}
			w := httptest.NewRecorder()
			h(w, r)
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d", w.Code, tc.want)
			}
			if tc.want == http.StatusUnauthorized && strings.Contains(w.Body.String(), "moov_") {
				t.Fatal("a refused scrape still carried series")
			}
		})
	}
}

func TestMetricsStaysOpenWithoutAToken(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	w := httptest.NewRecorder()
	handleMetrics(metrics.New(), "")(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (no token configured)", w.Code)
	}
}
