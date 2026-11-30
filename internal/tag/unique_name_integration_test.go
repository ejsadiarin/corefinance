package tag

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ejsadiarin/corefinance/internal/auth"
	db "github.com/ejsadiarin/corefinance/internal/db/sqlc"
	"github.com/ejsadiarin/corefinance/internal/testutil"
)

// A tag name is the owner's once: a create naming a tag the owner has,
// in any case, answers that tag, with or without the web's id.
func TestCreateTag_ANameTheOwnerHasAnswersThatTag_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewService(db.New(pool)))
	owner := uuid.New()

	rec := postTag(h, owner, `{"id":"`+uuid.NewString()+`","name":"inom"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	first := decodeTag(t, rec)

	// Another device's offline create of the same tag.
	rec = postTag(h, owner, `{"id":"`+uuid.NewString()+`","name":" Inom "}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, first.ID, decodeTag(t, rec).ID)

	rec = postTag(h, owner, `{"name":"INOM"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, first.ID, decodeTag(t, rec).ID)

	// Another owner's tag of that name is theirs.
	rec = postTag(h, uuid.New(), `{"name":"inom"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

	var count int
	require.NoError(t, pool.QueryRow(context.Background(), `SELECT count(*) FROM tags WHERE user_id = $1`, owner).Scan(&count))
	assert.Equal(t, 1, count)
}

func TestUpdateTag_RenamingOntoATakenNameIsRefused_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewService(db.New(pool)))
	owner := uuid.New()
	require.Equal(t, http.StatusCreated, postTag(h, owner, `{"name":"inom"}`).Code)
	trip := decodeTag(t, postTag(h, owner, `{"name":"trip"}`))

	ctx := auth.WithUserID(context.Background(), owner)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", trip.ID.String())
	req := httptest.NewRequest(http.MethodPut, "/api/budget/tags/"+trip.ID.String(), strings.NewReader(`{"name":"Inom"}`)).
		WithContext(context.WithValue(ctx, chi.RouteCtxKey, rctx))
	rec := httptest.NewRecorder()
	h.Update(rec, req)
	assert.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "#Inom")
}
