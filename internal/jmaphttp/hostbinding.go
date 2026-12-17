package jmaphttp

import (
	"encoding/json"
	"net/http"

	"github.com/GrupoNU/moov/internal/branding"
)

// Host binding: each mail domain has exactly one door.
//
// A host's branding.json may declare the mail domains it serves
// (internal/branding, domains.go, has the rule). It is enforced HERE, after a
// caller's credentials have been proven and before any handler runs, on every
// way a request can carry a mailbox identity:
//
//   - requireAuth, which every authenticated route in the table goes through,
//     for both schemes it accepts (Basic and a delegated Bearer session);
//   - requireAuthOrToken's token branch (the EventSource and download routes'
//     query-string tokens, minted on whatever host the PWA was on);
//   - the two delegated routes that mint a session (exchange and renew),
//     which authenticate themselves outside the table.
//
// Because it runs per request against the CURRENT binding, a session obtained
// through the wrong host before the binding existed stops working on its next
// request. The binding rides the branding store's cache (same TTL, dropped on
// every admin write), so `moovctl branding set -domains` takes effect within
// a minute without a restart, like every other branding change.
//
// The order is what keeps the mapping private: Basic validates the password
// first (a wrong password on the wrong host is today's 401, never this 403),
// a bearer session or token must resolve first, and only then is the host
// consulted. An unauthenticated prober learns nothing about which domain
// lives where.

// wrongHostCode is the machine-readable `code` of the 403, in the vocabulary
// the account problems already use (writeAccountProblem: `suspended`,
// `disabled`, `notProvisioned`). The PWA branches on it.
const wrongHostCode = "wrongHost"

// WrongHostRecorder counts refused wrong-host authentications. It is an
// OPTIONAL extension of RequestRecorder, discovered by type assertion, so the
// transport keeps its one-method metrics seam and the exporter
// (internal/metrics) satisfies both without this package importing it.
type WrongHostRecorder interface {
	// IncWrongHost counts one refusal; reason is one of branding's Refusal*
	// constants — a bounded label set, never a host or a mailbox.
	IncWrongHost(reason string)
}

// admitHost applies the host binding to an authenticated identity, writing
// the 403 and returning false when the mailbox must use another host.
func (s *Server) admitHost(w http.ResponseWriter, r *http.Request, id *Identity) bool {
	if id == nil {
		return true
	}
	host := branding.NormalizeHost(r.Host)
	verdict := s.branding.hostBinding().Admits(host, id.Account.Email)
	if verdict.OK {
		return true
	}
	if rec, ok := s.metrics.(WrongHostRecorder); ok {
		rec.IncWrongHost(verdict.Reason)
	}
	s.log.Info("jmaphttp: authentication refused on the wrong host",
		"host", host, "account_id", id.Account.ID, "reason", verdict.Reason, "owner", verdict.Owner)
	writeWrongHost(w, verdict.Owner)
	return false
}

// writeWrongHost writes the 403. `origin` names where the mailbox signs in
// when exactly one host claims its domain; it is absent when the mailbox
// belongs to a generic host (or its domain is in a conflict, which is the
// operator's to fix and not something a user can act on).
func writeWrongHost(w http.ResponseWriter, owner string) {
	body := map[string]any{
		"type":   "about:blank",
		"status": http.StatusForbidden,
		"code":   wrongHostCode,
		"detail": "this mailbox does not sign in through this address",
	}
	if owner != "" {
		body["origin"] = "https://" + owner
	}
	raw, err := json.Marshal(body)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// The verdict is per mailbox: nothing may cache it for anyone else.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", problemContentType)
	w.WriteHeader(http.StatusForbidden)
	_, _ = w.Write(raw)
}
