package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"

	"github.com/coder/websocket"

	"github.com/ejsadiarin/corefinance/internal/auth"
	"github.com/ejsadiarin/corefinance/internal/erase"
	"github.com/ejsadiarin/corefinance/internal/materialize"
)

func (s *Server) RegisterRoutes() http.Handler {
	r := chi.NewRouter()

	// Middleware stack
	r.Use(requestIDMiddleware)
	r.Use(slogMiddleware)
	r.Use(middleware.Recoverer)

	r.Get("/", s.HelloWorldHandler)

	// Liveness and readiness, outside the verifier. Monitors poll /health,
	// which must never touch the database (coregateway ADR-0007); /ready is for
	// on-demand and orchestrator readiness checks.
	r.Get("/health", s.healthHandler)
	r.Get("/ready", s.readyHandler)

	r.Get("/websocket", s.websocketHandler)

	// budget tracking routes. Identity is the verified internal JWT
	// only; X-User-ID from the wire is stripped and never trusted.
	// /priority-groups stays public (reference data, no user scope).
	r.Route("/api/budget", func(r chi.Router) {
		r.Use(s.Verifier.Middleware)
		r.Use(s.observeTimezone)
		// A deleted user's data; the gateway only (coregateway#279).
		r.Method(http.MethodDelete, "/owner", &erase.Handler{Pool: s.Pool})
		// priority groups (reference data)
		r.Get("/priority-groups", s.BudgetHandler.PriorityGroups)

		// Live exchange rates (ADR-0006).
		r.Get("/rates", s.RatesHandler.Get)
		r.Post("/rates/refresh", s.RatesHandler.Refresh)

		// Rule-created entries for review (#8).
		r.Get("/rule-entries", s.RuleEntryHandler.List)
		r.Get("/rule-entries/feed", s.RuleEntryHandler.Feed)

		// expense and income categories: a fixed list (ADR-0002)
		r.Route("/expense-categories", func(r chi.Router) {
			r.Get("/", s.CategoryHandler.ListExpense)
			r.Post("/", s.CategoryHandler.Fixed)
			r.Put("/{id}", s.CategoryHandler.Fixed)
			r.Delete("/{id}", s.CategoryHandler.Fixed)
		})

		r.Route("/income-categories", func(r chi.Router) {
			r.Get("/", s.CategoryHandler.ListIncome)
			r.Post("/", s.CategoryHandler.Fixed)
			r.Put("/{id}", s.CategoryHandler.Fixed)
			r.Delete("/{id}", s.CategoryHandler.Fixed)
		})

		// tags
		r.Route("/tags", func(r chi.Router) {
			r.Post("/", s.TagHandler.Create)
			r.Get("/", s.TagHandler.List)
			r.Get("/links", s.TagHandler.Links)
			r.Put("/{id}", s.TagHandler.Update)
			r.Delete("/{id}", s.TagHandler.Delete)
		})

		// expenses
		r.Route("/expenses", func(r chi.Router) {
			r.Post("/", s.ExpenseHandler.Create)
			r.Post("/skip", s.ExpenseHandler.Skip)
			r.Get("/", s.ExpenseHandler.List)
			r.Get("/search", s.ExpenseHandler.Search)
			r.Get("/check-skipped", s.ExpenseHandler.CheckSkipped)
			r.Get("/{id}", s.ExpenseHandler.Get)
			r.Put("/{id}", s.ExpenseHandler.Update)
			r.Delete("/{id}", s.ExpenseHandler.Delete)

			r.Post("/{id}/tags", s.TagHandler.AddTagToExpense)
			r.Get("/{id}/tags", s.TagHandler.GetTagsByExpenseID)
			r.Delete("/{id}/tags/{tag_id}", s.TagHandler.RemoveTagFromExpense)
			r.Put("/{id}/shares/{share_id}/paid", s.ExpenseHandler.SetSharePaid)
		})

		// incomes
		r.Route("/incomes", func(r chi.Router) {
			r.Post("/", s.IncomeHandler.Create)
			r.Post("/skip", s.IncomeHandler.Skip)
			r.Get("/", s.IncomeHandler.List)
			r.Get("/check-skipped", s.IncomeHandler.CheckSkipped)
			r.Get("/occurrences", s.IncomeHandler.GetOccurrences)
			r.Get("/{id}", s.IncomeHandler.Get)
			r.Put("/{id}", s.IncomeHandler.Update)
			r.Delete("/{id}", s.IncomeHandler.Delete)

			r.Post("/{id}/tags", s.TagHandler.AddTagToIncome)
			r.Get("/{id}/tags", s.TagHandler.GetTagsByIncomeID)
			r.Delete("/{id}/tags/{tag_id}", s.TagHandler.RemoveTagFromIncome)
		})

		// the current month's period budget, in short
		r.Get("/remaining", s.StatsHandler.Remaining)
		r.Get("/export", s.BudgetHandler.Export)
		r.Post("/import", s.BudgetHandler.Import)

		// stats
		r.Route("/stats", func(r chi.Router) {
			r.Get("/summary", s.StatsHandler.Summary)
			r.Get("/trends", s.StatsHandler.Trends)
			r.Get("/category-breakdown", s.StatsHandler.CategoryBreakdown)
			r.Get("/savings-rate", s.StatsHandler.SavingsRate)
		})

		// analytics
		r.Get("/analysis/503020", s.StatsHandler.FiftyThirtyTwenty)

		// budget analytics endpoints
		r.Get("/velocity", s.StatsHandler.SpendingVelocity)
		r.Get("/forecast/upcoming", s.StatsHandler.UpcomingBills)
		r.Get("/current-total-money", s.StatsHandler.CurrentTotalMoney)
		r.Get("/period-budget", s.StatsHandler.PeriodBudget)
		r.Get("/cash-flow", s.StatsHandler.CashFlow)

		// The days ahead (coregateway#242)
		r.Get("/outlook", s.OutlookHandler.Get)
		r.Put("/plan", s.OutlookHandler.SavePlan)
		r.Post("/plan/salary", s.OutlookHandler.MoveSalary)
		r.Post("/nudges/dismiss", s.OutlookHandler.Dismiss)
		r.Route("/trips", func(r chi.Router) {
			r.Post("/", s.OutlookHandler.CreateTrip)
			r.Put("/{id}", s.OutlookHandler.UpdateTrip)
			r.Delete("/{id}", s.OutlookHandler.DeleteTrip)
			r.Put("/{id}/expenses/{expense_id}", s.OutlookHandler.SetTripExpense)
		})

		// trends
		r.Get("/trends/month-over-month", s.StatsHandler.MonthOverMonthTrends)

		// recurring expense rules (full CRUD)
		r.Route("/recurring-expenses", func(r chi.Router) {
			r.Post("/", s.RecurringHandler.CreateExpenseRule)
			r.Get("/", s.RecurringHandler.ListExpenseRules)
			r.Get("/{id}", s.RecurringHandler.GetExpenseRule)
			r.Put("/{id}", s.RecurringHandler.UpdateExpenseRule)
			r.Delete("/{id}", s.RecurringHandler.DeleteExpenseRule)
		})

		// recurring income rules (full CRUD)
		r.Route("/recurring-incomes", func(r chi.Router) {
			r.Post("/", s.RecurringHandler.CreateIncomeRule)
			r.Get("/", s.RecurringHandler.ListIncomeRules)
			r.Get("/{id}", s.RecurringHandler.GetIncomeRule)
			r.Put("/{id}", s.RecurringHandler.UpdateIncomeRule)
			r.Delete("/{id}", s.RecurringHandler.DeleteIncomeRule)
		})
	})

	return r
}

func (s *Server) HelloWorldHandler(w http.ResponseWriter, r *http.Request) {
	resp := make(map[string]string)
	resp["message"] = "Hello World"

	jsonResp, err := json.Marshal(resp)
	if err != nil {
		slog.Error("error handling JSON marshal", "error", err)
	}

	_, _ = w.Write(jsonResp)
}

// healthHandler is liveness: the process is serving requests.
func (s *Server) healthHandler(w http.ResponseWriter, r *http.Request) {
	writeProbe(w, http.StatusOK, map[string]string{"status": "up"})
}

// readyHandler is readiness: the database answers a ping. The error is
// logged, not returned, since it can name the host and role.
func (s *Server) readyHandler(w http.ResponseWriter, r *http.Request) {
	stats := map[string]string{"status": "up"}
	code := http.StatusOK
	if err := s.Pool.Ping(r.Context()); err != nil {
		slog.Warn("server.readyHandler: database ping failed", "error", err)
		stats["status"] = "down"
		code = http.StatusServiceUnavailable
	}

	poolStats := s.Pool.Stat()
	stats["total_conns"] = fmt.Sprintf("%d", poolStats.TotalConns())
	stats["acquired_conns"] = fmt.Sprintf("%d", poolStats.AcquiredConns())
	stats["idle_conns"] = fmt.Sprintf("%d", poolStats.IdleConns())

	writeProbe(w, code, stats)
}

func writeProbe(w http.ResponseWriter, code int, body map[string]string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

func (s *Server) websocketHandler(w http.ResponseWriter, r *http.Request) {
	socket, err := websocket.Accept(w, r, nil)
	if err != nil {
		slog.Error("could not open websocket", "error", err)
		_, _ = w.Write([]byte("could not open websocket"))
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	defer socket.Close(websocket.StatusGoingAway, "server closing websocket")

	ctx := r.Context()
	socketCtx := socket.CloseRead(ctx)

	for {
		payload := fmt.Sprintf("server timestamp: %d", time.Now().UnixNano())
		err := socket.Write(socketCtx, websocket.MessageText, []byte(payload))
		if err != nil {
			break
		}
		time.Sleep(time.Second * 2)
	}
}

func requestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if id == "" {
			id = r.Header.Get("X-Correlation-ID")
		}
		if id == "" {
			id = uuid.New().String()
		}
		ctx := context.WithValue(r.Context(), middleware.RequestIDKey, id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func slogMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)

		next.ServeHTTP(ww, r)

		slog.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", ww.Status(),
			"bytes", ww.BytesWritten(),
			"duration", time.Since(start).String(),
			"request_id", middleware.GetReqID(r.Context()),
		)
	})
}

// observeTimezone records the zone in the request's token (coregateway
// ADR-0005) for the user it is about: the target of a targeted read,
// otherwise the caller. Background work dates that user's entries in it, and
// a change recomputes their rules' next due times (#16, #18). Best effort: a
// failure is logged and the request goes on; the next request records it.
func (s *Server) observeTimezone(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		userID, ok := auth.UserIDFromContext(ctx)
		if target, targeted := auth.ActAsFromContext(ctx); targeted {
			userID, ok = target, true
		}
		// A token without tz (minted before the gateway sent it) says nothing
		// about the user's zone: don't record it, or old and new tokens would
		// flip the schedule back and forth. The last-seen zone stands.
		if tz := auth.TimezoneFromContext(ctx); ok && tz != "" {
			if err := materialize.ObserveTimezone(ctx, s.Pool, userID, materialize.LoadZone(tz), time.Now()); err != nil {
				slog.Error("server.observeTimezone: failed", "error", err, "user_id", userID)
			}
		}
		next.ServeHTTP(w, r)
	})
}
