package rates

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/shopspring/decimal"
)

// Handler serves the live rates, so the web shows the ones saves use.
type Handler struct {
	live *Live
}

// NewHandler builds the handler; a nil live answers 503.
func NewHandler(live *Live) *Handler {
	return &Handler{live: live}
}

type ratesResponse struct {
	Base string `json:"base"`
	// Rates are PHP per one unit of each currency.
	Rates     map[string]decimal.Decimal `json:"rates"`
	FetchedAt time.Time                  `json:"fetched_at"`
}

// Get answers the live rates, at most an hour old while the source answers.
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	h.respond(w, r, (*Live).Current)
}

// Refresh fetches the live rates now and answers them.
func (h *Handler) Refresh(w http.ResponseWriter, r *http.Request) {
	h.respond(w, r, (*Live).Refresh)
}

func (h *Handler) respond(w http.ResponseWriter, r *http.Request, read func(*Live, context.Context) (Snapshot, error)) {
	if h.live == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "no live exchange rates"})
		return
	}
	snap, err := read(h.live, r.Context())
	if err != nil {
		slog.Warn("rates.Handler: live rates unavailable", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "live exchange rates are unavailable"})
		return
	}
	codes, err := h.live.ecb.supported(r.Context())
	if err != nil {
		slog.Warn("rates.Handler: currency list unavailable", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "live exchange rates are unavailable"})
		return
	}
	out := ratesResponse{Base: "PHP", Rates: make(map[string]decimal.Decimal, len(codes)), FetchedAt: snap.FetchedAt}
	for code := range codes {
		if v, ok := snap.PHP[code]; ok {
			out.Rates[code] = v
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// writeJSON stands in for helper.RespondJSON: helper imports this package.
func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		slog.Error("rates.writeJSON: encode failed", "error", err)
	}
}
