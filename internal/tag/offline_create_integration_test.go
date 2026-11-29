package tag

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ejsadiarin/corefinance/internal/auth"
	db "github.com/ejsadiarin/corefinance/internal/db/sqlc"
	"github.com/ejsadiarin/corefinance/internal/testutil"
)

func postTag(h *Handler, owner uuid.UUID, body string) *httptest.ResponseRecorder {
	ctx := auth.WithUserID(context.Background(), owner)
	req := httptest.NewRequest(http.MethodPost, "/api/budget/tags", strings.NewReader(body)).WithContext(ctx)
	rec := httptest.NewRecorder()
	h.Create(rec, req)
	return rec
}

func decodeTag(t *testing.T, rec *httptest.ResponseRecorder) db.Tag {
	t.Helper()
	var tag db.Tag
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &tag), rec.Body.String())
	return tag
}

// The web picks the id (ADR-0004): repeating it is a resend, and another
// owner's id is a plain 409.
func TestCreateTag_WithTheWebsID_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewService(db.New(pool)))
	owner := uuid.New()
	id := uuid.NewString()

	rec := postTag(h, owner, `{"id":"`+id+`","name":"Urgent"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	assert.Equal(t, uuid.MustParse(id), decodeTag(t, rec).ID)

	rec = postTag(h, owner, `{"id":"`+id+`","name":"Other"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	same := decodeTag(t, rec)
	assert.Equal(t, uuid.MustParse(id), same.ID)
	assert.Equal(t, "Urgent", same.Name)

	rec = postTag(h, uuid.New(), `{"id":"`+id+`","name":"Secret"}`)
	assert.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	assert.NotContains(t, rec.Body.String(), "Secret")

	// Without the web's id the service picks one, as before.
	rec = postTag(h, owner, `{"name":"Later"}`)
	assert.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	assert.NotEqual(t, uuid.Nil, decodeTag(t, rec).ID)

	// The refused cross-owner create changed nothing of the owner's.
	rec = postTag(h, owner, `{"id":"`+id+`","name":"Resent"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, "Urgent", decodeTag(t, rec).Name)

	for _, bad := range []string{"nope", uuid.Nil.String()} {
		rec = postTag(h, owner, `{"id":"`+bad+`","name":"x"}`)
		assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	}
}

// A create racing its own resend makes one tag: the id conflict leaves the
// first one to answer 201 and the rest 200.
func TestCreateTag_ConcurrentResendsMakeOneTag_Integration(t *testing.T) {
	pool := testutil.SetupTestDB(t)
	h := NewHandler(NewService(db.New(pool)))
	owner, id := uuid.New(), uuid.New()

	const n = 8
	codes := make([]int, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = postTag(h, owner, `{"id":"`+id.String()+`","name":"Urgent"}`).Code
		}()
	}
	wg.Wait()

	created := 0
	for _, code := range codes {
		require.Contains(t, []int{http.StatusCreated, http.StatusOK}, code)
		if code == http.StatusCreated {
			created++
		}
	}
	assert.Equal(t, 1, created)
	var count int
	require.NoError(t, pool.QueryRow(context.Background(), `SELECT count(*) FROM tags WHERE id = $1`, id).Scan(&count))
	assert.Equal(t, 1, count)
}
