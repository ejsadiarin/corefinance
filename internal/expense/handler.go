package expense

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/ejsadiarin/corefinance/internal/category"
	"github.com/ejsadiarin/corefinance/internal/fieldedits"
	"github.com/ejsadiarin/corefinance/internal/helper"
	"github.com/ejsadiarin/corefinance/internal/occurred"
	"github.com/google/uuid"
)

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	var req CreateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		helper.RespondErrorJSON(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if _, err := helper.ParseRecordID(req.ID); err != nil {
		helper.RespondErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := fieldedits.EditTime(req.EditedAt, time.Now()); err != nil {
		helper.RespondErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := category.CheckExpense(req.CategoryID); err != nil {
		helper.RespondErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := helper.ValidateAmount(req.Amount, "amount"); err != nil {
		helper.RespondErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := helper.ValidatePriority(req.Priority); err != nil {
		helper.RespondErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := helper.ValidateStatus(req.Status); err != nil {
		helper.RespondErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := helper.ValidateDate(req.ExpenseDate, "expense_date"); err != nil {
		helper.RespondErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := occurred.ValidateTime(req.Time); err != nil {
		helper.RespondErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	userID, ok := helper.GetUserID(w, r)
	if !ok {
		return
	}
	slog.Debug("expense.Create: request received", "user_id", userID)
	expense, created, err := h.service.Create(r.Context(), userID, req)
	if err != nil {
		slog.Error("expense.Create: failed", "error", err, "user_id", userID)
		helper.RespondServiceError(w, err)
		return
	}
	view, err := h.expenseView(r.Context(), userID, expense, nil, nil, nil)
	if err != nil {
		slog.Error("expense.Create: shares failed", "error", err, "user_id", userID)
		helper.RespondErrorJSON(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !created {
		slog.Info("expense.Create: resend of a saved expense", "id", expense.ID, "user_id", userID)
		helper.RespondJSON(w, http.StatusOK, view)
		return
	}
	slog.Info("expense.Create: expense created", "id", expense.ID, "user_id", userID)
	helper.RespondJSON(w, http.StatusCreated, view)
}

func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	id, ok := helper.ParseUUID(w, r, "id")
	if !ok {
		return
	}
	userID, ok := helper.ResolveTargetUser(w, r)
	if !ok {
		return
	}
	slog.Debug("expense.Get: request received", "id", id, "user_id", userID)
	expense, err := h.service.Get(r.Context(), id, userID)
	if err != nil {
		slog.Error("expense.Get: failed", "error", err, "id", id, "user_id", userID)
		helper.RespondErrorJSON(w, http.StatusNotFound, "expense not found")
		return
	}
	view, err := h.expenseView(r.Context(), userID, expenseFromGetRow(expense),
		textPtr(expense.CategoryName), textPtr(expense.CategoryColor), textPtr(expense.CategoryIcon))
	if err != nil {
		slog.Error("expense.Get: shares failed", "error", err, "id", id, "user_id", userID)
		helper.RespondErrorJSON(w, http.StatusInternalServerError, err.Error())
		return
	}
	slog.Debug("expense.Get: success", "id", id, "user_id", userID)
	helper.RespondJSON(w, http.StatusOK, view)
}

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	userID, ok := helper.ResolveTargetUser(w, r)
	if !ok {
		return
	}
	if r.URL.Query().Has("ids") {
		h.listByIDs(w, r, userID)
		return
	}
	slog.Debug("expense.List: request received", "user_id", userID)
	params := ListParams{
		StartDate:  helper.ParseQueryString(r, "start_date"),
		EndDate:    helper.ParseQueryString(r, "end_date"),
		CategoryID: helper.ParseQueryString(r, "category_id"),
		Priority:   helper.ParseQueryString(r, "priority"),
		Status:     helper.ParseQueryString(r, "status"),
		Page:       helper.ParseQueryInt(r, "page", 1),
		PageSize:   helper.ParseQueryInt(r, "page_size", 50),
	}
	expenses, err := h.service.List(r.Context(), userID, params)
	if err != nil {
		slog.Error("expense.List: failed", "error", err, "user_id", userID)
		helper.RespondErrorJSON(w, http.StatusInternalServerError, err.Error())
		return
	}
	rows := make([]viewRow, len(expenses))
	for i, e := range expenses {
		rows[i] = viewRow{
			expense: expenseFromListRow(e),
			name:    textPtr(e.CategoryName), color: textPtr(e.CategoryColor), icon: textPtr(e.CategoryIcon),
		}
	}
	views, err := h.expenseViews(r.Context(), userID, rows)
	if err != nil {
		slog.Error("expense.List: shares failed", "error", err, "user_id", userID)
		helper.RespondErrorJSON(w, http.StatusInternalServerError, err.Error())
		return
	}
	slog.Debug("expense.List: success", "user_id", userID, "count", len(views))
	helper.RespondJSON(w, http.StatusOK, views)
}

// listByIDs answers GET /expenses?ids=a,b,c: the caller's expenses among
// those ids. Ids that don't exist or belong to someone else are left out
// rather than failing the request, so a caller reads a missing one as
// deleted.
func (h *Handler) listByIDs(w http.ResponseWriter, r *http.Request, userID uuid.UUID) {
	ids, err := helper.ParseIDList(r.URL.Query().Get("ids"))
	if err != nil {
		helper.RespondErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	expenses, err := h.service.ListByIDs(r.Context(), userID, ids)
	if err != nil {
		slog.Error("expense.ListByIDs: failed", "error", err, "user_id", userID)
		helper.RespondErrorJSON(w, http.StatusInternalServerError, "failed to fetch expenses")
		return
	}
	rows := make([]viewRow, len(expenses))
	for i, e := range expenses {
		rows[i] = viewRow{
			expense: expenseFromListByIDsRow(e),
			name:    textPtr(e.CategoryName), color: textPtr(e.CategoryColor), icon: textPtr(e.CategoryIcon),
		}
	}
	views, err := h.expenseViews(r.Context(), userID, rows)
	if err != nil {
		slog.Error("expense.ListByIDs: shares failed", "error", err, "user_id", userID)
		helper.RespondErrorJSON(w, http.StatusInternalServerError, "failed to fetch expenses")
		return
	}
	helper.RespondJSON(w, http.StatusOK, views)
}

func (h *Handler) Search(w http.ResponseWriter, r *http.Request) {
	userID, ok := helper.ResolveTargetUser(w, r)
	if !ok {
		return
	}
	query := r.URL.Query().Get("q")
	if query == "" {
		helper.RespondErrorJSON(w, http.StatusBadRequest, "query parameter 'q' is required")
		return
	}
	slog.Debug("expense.Search: request received", "user_id", userID, "query", query)
	params := SearchParams{
		Query:    query,
		Page:     helper.ParseQueryInt(r, "page", 1),
		PageSize: helper.ParseQueryInt(r, "page_size", 50),
	}
	expenses, err := h.service.Search(r.Context(), userID, params)
	if err != nil {
		slog.Error("expense.Search: failed", "error", err, "user_id", userID)
		helper.RespondErrorJSON(w, http.StatusInternalServerError, err.Error())
		return
	}
	rows := make([]viewRow, len(expenses))
	for i, e := range expenses {
		rows[i] = viewRow{
			expense: expenseFromSearchRow(e),
			name:    textPtr(e.CategoryName), color: textPtr(e.CategoryColor), icon: textPtr(e.CategoryIcon),
		}
	}
	views, err := h.expenseViews(r.Context(), userID, rows)
	if err != nil {
		slog.Error("expense.Search: shares failed", "error", err, "user_id", userID)
		helper.RespondErrorJSON(w, http.StatusInternalServerError, err.Error())
		return
	}
	slog.Debug("expense.Search: success", "user_id", userID, "count", len(views))
	helper.RespondJSON(w, http.StatusOK, views)
}

func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	id, ok := helper.ParseUUID(w, r, "id")
	if !ok {
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		helper.RespondErrorJSON(w, http.StatusBadRequest, "invalid request body")
		return
	}
	var req UpdateRequest
	if err := json.Unmarshal(body, &req); err != nil {
		helper.RespondErrorJSON(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.EditedAt != nil {
		// A timed write carries only the fields it changes (ADR-0004).
		if req.Carried, err = fieldedits.Carried(body); err != nil {
			helper.RespondErrorJSON(w, http.StatusBadRequest, "invalid request body")
			return
		}
	}
	if err := validateUpdate(req); err != nil {
		helper.RespondErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	userID, ok := helper.GetUserID(w, r)
	if !ok {
		return
	}
	slog.Debug("expense.Update: request received", "id", id, "user_id", userID)
	expense, err := h.service.Update(r.Context(), id, userID, req)
	if err != nil {
		slog.Error("expense.Update: failed", "error", err, "id", id, "user_id", userID)
		helper.RespondServiceError(w, err)
		return
	}
	view, err := h.expenseView(r.Context(), userID, expense, nil, nil, nil)
	if err != nil {
		slog.Error("expense.Update: shares failed", "error", err, "id", id, "user_id", userID)
		helper.RespondErrorJSON(w, http.StatusInternalServerError, err.Error())
		return
	}
	slog.Info("expense.Update: expense updated", "id", id, "user_id", userID)
	helper.RespondJSON(w, http.StatusOK, view)
}

// validateUpdate checks the fields an edit carries.
func validateUpdate(req UpdateRequest) error {
	if _, err := fieldedits.EditTime(req.EditedAt, time.Now()); err != nil {
		return err
	}
	has := func(field string) bool { return req.Carried == nil || req.Carried[field] }
	checks := []struct {
		field string
		check func() error
	}{
		{"category_id", func() error { return category.CheckExpense(req.CategoryID) }},
		{"amount", func() error { return helper.ValidateAmount(req.Amount, "amount") }},
		{"priority", func() error { return helper.ValidatePriority(req.Priority) }},
		{"status", func() error { return helper.ValidateStatus(req.Status) }},
		{"expense_date", func() error { return helper.ValidateDate(req.ExpenseDate, "expense_date") }},
		{"time", func() error { return occurred.ValidateTime(req.Time) }},
	}
	for _, c := range checks {
		if has(c.field) {
			if err := c.check(); err != nil {
				return err
			}
		}
	}
	return nil
}

func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	id, ok := helper.ParseUUID(w, r, "id")
	if !ok {
		return
	}
	userID, ok := helper.GetUserID(w, r)
	if !ok {
		return
	}
	slog.Debug("expense.Delete: request received", "id", id, "user_id", userID)
	if err := h.service.Delete(r.Context(), id, userID); err != nil {
		slog.Error("expense.Delete: failed", "error", err, "id", id, "user_id", userID)
		helper.RespondServiceError(w, err)
		return
	}
	slog.Info("expense.Delete: expense deleted", "id", id, "user_id", userID)
	helper.RespondJSON(w, http.StatusNoContent, nil)
}

func (h *Handler) Skip(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		helper.RespondErrorJSON(w, http.StatusBadRequest, "invalid request body")
		return
	}
	id, err := uuid.Parse(req.ID)
	if err != nil {
		helper.RespondErrorJSON(w, http.StatusBadRequest, "invalid expense id")
		return
	}
	userID, ok := helper.GetUserID(w, r)
	if !ok {
		return
	}
	slog.Debug("expense.Skip: request received", "id", id, "user_id", userID)
	if err := h.service.Skip(r.Context(), id, userID); err != nil {
		slog.Error("expense.Skip: failed", "error", err, "id", id, "user_id", userID)
		helper.RespondServiceError(w, err)
		return
	}
	slog.Info("expense.Skip: expense skipped", "id", id, "user_id", userID)
	helper.RespondJSON(w, http.StatusOK, map[string]string{"status": "skipped"})
}

func (h *Handler) SetSharePaid(w http.ResponseWriter, r *http.Request) {
	id, ok := helper.ParseUUID(w, r, "id")
	if !ok {
		return
	}
	shareID, ok := helper.ParseUUID(w, r, "share_id")
	if !ok {
		return
	}
	var req SetSharePaidRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		helper.RespondErrorJSON(w, http.StatusBadRequest, "invalid request body")
		return
	}
	userID, ok := helper.GetUserID(w, r)
	if !ok {
		return
	}
	slog.Debug("expense.SetSharePaid: request received", "id", id, "share_id", shareID, "user_id", userID)
	expense, err := h.service.SetSharePaid(r.Context(), userID, id, shareID, req)
	if err != nil {
		slog.Error("expense.SetSharePaid: failed", "error", err, "id", id, "share_id", shareID, "user_id", userID)
		helper.RespondServiceError(w, err)
		return
	}
	view, err := h.expenseView(r.Context(), userID, expense, nil, nil, nil)
	if err != nil {
		slog.Error("expense.SetSharePaid: shares failed", "error", err, "id", id, "user_id", userID)
		helper.RespondErrorJSON(w, http.StatusInternalServerError, err.Error())
		return
	}
	helper.RespondJSON(w, http.StatusOK, view)
}

func (h *Handler) CheckSkipped(w http.ResponseWriter, r *http.Request) {
	userID, ok := helper.ResolveTargetUser(w, r)
	if !ok {
		return
	}
	startDate := r.URL.Query().Get("start_date")
	endDate := r.URL.Query().Get("end_date")
	if startDate == "" || endDate == "" {
		helper.RespondErrorJSON(w, http.StatusBadRequest, "start_date and end_date are required")
		return
	}
	slog.Debug("expense.CheckSkipped: request received", "user_id", userID)
	skipped, err := h.service.CheckSkipped(r.Context(), userID, startDate, endDate)
	if err != nil {
		slog.Error("expense.CheckSkipped: failed", "error", err, "user_id", userID)
		helper.RespondErrorJSON(w, http.StatusInternalServerError, err.Error())
		return
	}
	slog.Debug("expense.CheckSkipped: success", "user_id", userID, "is_skipped", skipped)
	helper.RespondJSON(w, http.StatusOK, map[string]bool{"is_skipped": skipped})
}
