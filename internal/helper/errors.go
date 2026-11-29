package helper

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/ejsadiarin/corefinance/internal/rates"
)

// ErrIDTaken is a create whose id another owner already holds (ADR-0004).
// It answers a plain 409 that says nothing about that record.
var ErrIDTaken = errors.New("id already in use")

// ErrNotFound is a record the owner doesn't hold, or that is gone: an edit
// to a record deleted on another device is 404 (ADR-0004).
var ErrNotFound = errors.New("not found")

// ErrBadRecordID is a create id that is not a UUID, or is the nil UUID.
var ErrBadRecordID = errors.New("id must be a non-nil UUID")

// ParseRecordID reads the optional id a create carries (ADR-0004): nil when
// absent, so the service picks one.
func ParseRecordID(raw *string) (*uuid.UUID, error) {
	if raw == nil {
		return nil, nil
	}
	id, err := uuid.Parse(*raw)
	if err != nil || id == uuid.Nil {
		return nil, ErrBadRecordID
	}
	return &id, nil
}

// ValidateDate checks a YYYY-MM-DD date.
func ValidateDate(value, fieldName string) error {
	if value == "" {
		return fmt.Errorf("%s is required", fieldName)
	}
	if _, err := time.Parse("2006-01-02", value); err != nil {
		return fmt.Errorf("%s must be YYYY-MM-DD", fieldName)
	}
	return nil
}

// RespondServiceError maps the exchange-rate refusals to the client statuses
// ADR-0003 promises, a record that is gone to 404 and a taken id to 409
// (ADR-0004), and everything else to 500.
func RespondServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, rates.ErrUnsupportedCurrency):
		RespondErrorJSON(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, rates.ErrRateUnavailable):
		RespondErrorJSON(w, http.StatusBadGateway, err.Error())
	case errors.Is(err, ErrBadRecordID):
		RespondErrorJSON(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, ErrNotFound):
		RespondErrorJSON(w, http.StatusNotFound, ErrNotFound.Error())
	case errors.Is(err, ErrIDTaken):
		RespondErrorJSON(w, http.StatusConflict, ErrIDTaken.Error())
	default:
		RespondErrorJSON(w, http.StatusInternalServerError, err.Error())
	}
}
