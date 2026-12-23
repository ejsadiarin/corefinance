package outlook

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"github.com/ejsadiarin/corefinance/internal/helper"
	"github.com/ejsadiarin/corefinance/internal/stats"
)

type Handler struct{ service *Service }

func NewHandler(s *Service) *Handler { return &Handler{service: s} }

// maxBody bounds a write; none here is more than a few fields.
const maxBody = 16 << 10

// Get answers GET /outlook.
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	start, err := stats.ParseWeekStart(r.URL.Query().Get("week_start"))
	if err != nil {
		helper.RespondErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	userID, ok := helper.ResolveTargetUser(w, r)
	if !ok {
		return
	}
	o, err := h.service.Outlook(r.Context(), userID, start)
	if err != nil {
		fail(w, "outlook.Get", userID, err)
		return
	}
	helper.RespondJSON(w, http.StatusOK, o)
}

func (h *Handler) SavePlan(w http.ResponseWriter, r *http.Request) {
	var req PlanRequest
	if userID, ok := read(w, r, &req); ok {
		done(w, "outlook.SavePlan", userID, h.service.SavePlan(r.Context(), userID, req))
	}
}

func (h *Handler) MoveSalary(w http.ResponseWriter, r *http.Request) {
	var req SalaryRequest
	if userID, ok := read(w, r, &req); ok {
		done(w, "outlook.MoveSalary", userID, h.service.MoveSalary(r.Context(), userID, req))
	}
}

func (h *Handler) Dismiss(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key string `json:"key"`
	}
	if userID, ok := read(w, r, &req); ok {
		done(w, "outlook.Dismiss", userID, h.service.Dismiss(r.Context(), userID, req.Key))
	}
}

func (h *Handler) CreateTrip(w http.ResponseWriter, r *http.Request) {
	var req TripRequest
	userID, ok := read(w, r, &req)
	if !ok {
		return
	}
	id, err := h.service.CreateTrip(r.Context(), userID, req)
	if err != nil {
		fail(w, "outlook.CreateTrip", userID, err)
		return
	}
	helper.RespondJSON(w, http.StatusCreated, map[string]uuid.UUID{"id": id})
}

func (h *Handler) UpdateTrip(w http.ResponseWriter, r *http.Request) {
	id, ok := helper.ParseUUID(w, r, "id")
	if !ok {
		return
	}
	var req TripRequest
	if userID, ok := read(w, r, &req); ok {
		done(w, "outlook.UpdateTrip", userID, h.service.UpdateTrip(r.Context(), userID, id, req))
	}
}

func (h *Handler) DeleteTrip(w http.ResponseWriter, r *http.Request) {
	id, ok := helper.ParseUUID(w, r, "id")
	if !ok {
		return
	}
	if userID, ok := helper.GetUserID(w, r); ok {
		done(w, "outlook.DeleteTrip", userID, h.service.DeleteTrip(r.Context(), userID, id))
	}
}

func (h *Handler) SetTripExpense(w http.ResponseWriter, r *http.Request) {
	trip, ok := helper.ParseUUID(w, r, "id")
	if !ok {
		return
	}
	expense, ok := helper.ParseUUID(w, r, "expense_id")
	if !ok {
		return
	}
	var req struct {
		Included *bool `json:"included"`
	}
	userID, ok := read(w, r, &req)
	if !ok {
		return
	}
	if req.Included == nil {
		helper.RespondErrorJSON(w, http.StatusBadRequest, "included must be true or false")
		return
	}
	done(w, "outlook.SetTripExpense", userID, h.service.SetTripExpense(r.Context(), userID, trip, expense, *req.Included))
}

// read is the caller and their request body.
func read(w http.ResponseWriter, r *http.Request, into any) (uuid.UUID, bool) {
	userID, ok := helper.GetUserID(w, r)
	if !ok {
		return uuid.Nil, false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(into); err != nil {
		helper.RespondErrorJSON(w, http.StatusBadRequest, "invalid request body")
		return uuid.Nil, false
	}
	return userID, true
}

func done(w http.ResponseWriter, op string, userID uuid.UUID, err error) {
	if err != nil {
		fail(w, op, userID, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func fail(w http.ResponseWriter, op string, userID uuid.UUID, err error) {
	slog.Error(op+": failed", "error", err, "user_id", userID)
	if noTable(err) {
		helper.RespondErrorJSON(w, http.StatusServiceUnavailable, "this needs the latest database migration (make migrate-up)")
		return
	}
	helper.RespondServiceError(w, err)
}
