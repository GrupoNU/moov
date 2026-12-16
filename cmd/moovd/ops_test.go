package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/GrupoNU/moov/internal/metrics"
	"github.com/GrupoNU/moov/internal/store"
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

// fakeSnapshotStore answers a scrape from fixed rows.
type fakeSnapshotStore struct {
	accounts []store.Account
	progress map[int64]time.Time
}

func (f fakeSnapshotStore) ListAccounts(context.Context) ([]store.Account, error) {
	return f.accounts, nil
}

func (f fakeSnapshotStore) ListCheckpoints(context.Context, int64) ([]store.SyncCheckpoint, error) {
	return []store.SyncCheckpoint{{BreakerState: store.BreakerClosed}}, nil
}

func (f fakeSnapshotStore) AccountLastProgressAt(_ context.Context, id int64) (*time.Time, error) {
	t, ok := f.progress[id]
	if !ok {
		return nil, nil
	}
	return &t, nil
}

// TestSyncLagSkipsDisabledAccounts: a disabled account (suspended, being
// deleted, or `moovctl account disable`) is not synced, so its last progress
// only ages and a lag series for it is a guaranteed false alert. It gets no
// lag and no breaker sample; active accounts keep theirs.
func TestSyncLagSkipsDisabledAccounts(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	st := fakeSnapshotStore{
		accounts: []store.Account{
			{ID: 1, State: store.AccountActive},
			{ID: 2, State: store.AccountDisabled},
		},
		progress: map[int64]time.Time{1: now.Add(-30 * time.Second), 2: now.Add(-9 * 24 * time.Hour)},
	}
	lag, breaker := syncSnapshot(context.Background(), st, now, slog.New(slog.NewTextHandler(io.Discard, nil)))

	for name, samples := range map[string][]metrics.Sample{"lag": lag, "breaker": breaker} {
		if len(samples) != 1 || samples[0].Labels["account"] != "1" {
			t.Errorf("%s samples = %+v, want exactly account 1", name, samples)
		}
	}
	if len(lag) == 1 && lag[0].Value != 30 {
		t.Errorf("lag of the active account = %v, want 30", lag[0].Value)
	}
}
