package tag

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	db "github.com/ejsadiarin/corefinance/internal/db/sqlc"
	"github.com/ejsadiarin/corefinance/internal/helper"
)

type Service struct {
	queries db.Querier
}

func NewService(queries db.Querier) *Service {
	return &Service{queries: queries}
}

// Create saves a new tag. A create with the web's id is a resend when the
// owner already holds that id (created false); an id another owner holds
// is helper.ErrIDTaken (ADR-0004).
func (s *Service) Create(ctx context.Context, userID uuid.UUID, req CreateRequest) (db.Tag, bool, error) {
	slog.Debug("tag.Service.Create", "user_id", userID)
	id, err := helper.ParseRecordID(req.ID)
	if err != nil {
		return db.Tag{}, false, err
	}
	params := db.CreateTagParams{
		UserID: userID,
		Name:   req.Name,
		Color:  helper.ToPgText(req.Color),
	}
	if id == nil {
		tag, err := s.queries.CreateTag(ctx, params)
		if nameTaken(err) {
			return s.named(ctx, userID, req.Name)
		}
		return tag, err == nil, err
	}
	tag, err := s.queries.CreateTagWithID(ctx, db.CreateTagWithIDParams{
		ID:     *id,
		UserID: params.UserID,
		Name:   params.Name,
		Color:  params.Color,
	})
	if nameTaken(err) {
		// Another device made a tag of this name first: the owner's tag is
		// that one, and the web moves its queued links onto its id.
		return s.named(ctx, userID, req.Name)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		// The id is taken: by a racing resend of the owner's, or by another
		// owner's tag.
		held, err := s.queries.GetTag(ctx, db.GetTagParams{ID: *id, UserID: userID})
		if errors.Is(err, pgx.ErrNoRows) {
			return db.Tag{}, false, helper.ErrIDTaken
		}
		return held, false, err
	}
	if err != nil {
		return db.Tag{}, false, err
	}
	return tag, true, nil
}

// nameTaken tells a write refused because the owner already has a tag of
// that name (tags_owner_name_key).
func nameTaken(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "tags_owner_name_key"
}

// named is the owner's existing tag of this name, answered to a create as
// a tag already there (created false).
func (s *Service) named(ctx context.Context, userID uuid.UUID, name string) (db.Tag, bool, error) {
	tag, err := s.queries.GetTagByName(ctx, db.GetTagByNameParams{UserID: userID, Name: name})
	return tag, false, err
}

func (s *Service) List(ctx context.Context, userID uuid.UUID) ([]db.Tag, error) {
	slog.Debug("tag.Service.List", "user_id", userID)
	return s.queries.ListTags(ctx, userID)
}

func (s *Service) Get(ctx context.Context, id uuid.UUID, userID uuid.UUID) (db.Tag, error) {
	slog.Debug("tag.Service.Get", "id", id, "user_id", userID)
	return s.queries.GetTag(ctx, db.GetTagParams{
		ID:     id,
		UserID: userID,
	})
}

func (s *Service) Update(ctx context.Context, id uuid.UUID, userID uuid.UUID, req UpdateRequest) (db.Tag, error) {
	slog.Debug("tag.Service.Update", "id", id, "user_id", userID)
	tag, err := s.queries.UpdateTag(ctx, db.UpdateTagParams{
		ID:     id,
		UserID: userID,
		Name:   req.Name,
		Color:  helper.ToPgText(req.Color),
	})
	if nameTaken(err) {
		return db.Tag{}, helper.Conflict("you already have a tag named #%s", strings.TrimSpace(req.Name))
	}
	return tag, err
}

func (s *Service) Delete(ctx context.Context, id uuid.UUID, userID uuid.UUID) error {
	slog.Debug("tag.Service.Delete", "id", id, "user_id", userID)
	return s.queries.DeleteTag(ctx, db.DeleteTagParams{
		ID:     id,
		UserID: userID,
	})
}

func (s *Service) AddTagToExpense(ctx context.Context, expenseID, tagID uuid.UUID) error {
	slog.Debug("tag.Service.AddTagToExpense", "expense_id", expenseID, "tag_id", tagID)
	return s.queries.AddTagToExpense(ctx, db.AddTagToExpenseParams{
		ExpenseID: expenseID,
		TagID:     tagID,
	})
}

func (s *Service) RemoveTagFromExpense(ctx context.Context, expenseID, tagID uuid.UUID) error {
	slog.Debug("tag.Service.RemoveTagFromExpense", "expense_id", expenseID, "tag_id", tagID)
	return s.queries.RemoveTagFromExpense(ctx, db.RemoveTagFromExpenseParams{
		ExpenseID: expenseID,
		TagID:     tagID,
	})
}

func (s *Service) GetTagsByExpenseID(ctx context.Context, expenseID uuid.UUID) ([]db.Tag, error) {
	slog.Debug("tag.Service.GetTagsByExpenseID", "expense_id", expenseID)
	return s.queries.GetTagsByExpenseID(ctx, expenseID)
}

func (s *Service) AddTagToIncome(ctx context.Context, incomeID, tagID uuid.UUID) error {
	slog.Debug("tag.Service.AddTagToIncome", "income_id", incomeID, "tag_id", tagID)
	return s.queries.AddTagToIncome(ctx, db.AddTagToIncomeParams{
		IncomeID: incomeID,
		TagID:    tagID,
	})
}

func (s *Service) RemoveTagFromIncome(ctx context.Context, incomeID, tagID uuid.UUID) error {
	slog.Debug("tag.Service.RemoveTagFromIncome", "income_id", incomeID, "tag_id", tagID)
	return s.queries.RemoveTagFromIncome(ctx, db.RemoveTagFromIncomeParams{
		IncomeID: incomeID,
		TagID:    tagID,
	})
}

func (s *Service) GetTagsByIncomeID(ctx context.Context, incomeID uuid.UUID) ([]db.Tag, error) {
	slog.Debug("tag.Service.GetTagsByIncomeID", "income_id", incomeID)
	return s.queries.GetTagsByIncomeID(ctx, incomeID)
}

// Links lists which tags every expense and income of a user carries, so a
// list of records can show its tags without a request per record.
func (s *Service) Links(ctx context.Context, userID uuid.UUID) (Links, error) {
	exp, err := s.queries.ListAllExpenseTagsByUser(ctx, userID)
	if err != nil {
		return Links{}, err
	}
	inc, err := s.queries.ListAllIncomeTagsByUser(ctx, userID)
	if err != nil {
		return Links{}, err
	}
	out := Links{Expenses: make([]Link, 0, len(exp)), Incomes: make([]Link, 0, len(inc))}
	for _, l := range exp {
		out.Expenses = append(out.Expenses, Link{RecordID: l.ExpenseID, TagID: l.TagID})
	}
	for _, l := range inc {
		out.Incomes = append(out.Incomes, Link{RecordID: l.IncomeID, TagID: l.TagID})
	}
	return out, nil
}
