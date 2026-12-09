// Package httpapi holds the HTTP conventions of ADR-0009: the response
// envelope, error mapping, request parsing helpers and the router.
package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"reflect"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/database"
	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"
	"gorm.io/gorm"
)

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// OK writes {"data": data} with the given status.
func OK(c *gin.Context, status int, data any) {
	c.JSON(status, gin.H{"data": data})
}

// Meta is the pagination block of a list response.
type Meta struct {
	Page    int   `json:"page"`
	PerPage int   `json:"per_page"`
	Total   int64 `json:"total"`
}

// List writes a paginated list. A nil slice is written as [].
func List(c *gin.Context, items any, total int64, p Page) {
	if v := reflect.ValueOf(items); items == nil || (v.Kind() == reflect.Slice && v.IsNil()) {
		items = []any{}
	}
	c.JSON(http.StatusOK, gin.H{
		"data": items,
		"meta": Meta{Page: p.Page, PerPage: p.PerPage, Total: total},
	})
}

// Fail aborts the request with the error envelope. Errors that are not
// recognised are logged and answered with a generic 500.
func Fail(c *gin.Context, err error) {
	status, body := mapError(err)
	if status == http.StatusInternalServerError {
		slog.Error("unhandled error", "error", database.RedactError(err), "method", c.Request.Method, "path", c.Request.URL.Path)
	} else if status >= 500 {
		// Upstream failures: log the cause (never returned to the client).
		// Causes come from GitLab/Keycloak responses and carry no tokens.
		slog.Warn("upstream error", "code", body.Code, "cause", errors.Unwrap(err), "method", c.Request.Method, "path", c.Request.URL.Path)
	}
	c.AbortWithStatusJSON(status, gin.H{"error": body})
}

func mapError(err error) (int, errorBody) {
	var ae *apperr.Error
	var ve validator.ValidationErrors
	var se *json.SyntaxError
	var ue *json.UnmarshalTypeError
	switch {
	case errors.As(err, &ae):
		return ae.Status, errorBody{Code: ae.Code, Message: ae.Message}
	case errors.Is(err, gorm.ErrRecordNotFound):
		return http.StatusNotFound, errorBody{Code: apperr.ErrNotFound.Code, Message: apperr.ErrNotFound.Message}
	case errors.As(err, &ve), errors.As(err, &se), errors.As(err, &ue):
		return apperr.ErrValidation.Status, errorBody{Code: apperr.ErrValidation.Code, Message: err.Error()}
	// Only the bare sentinels returned by json.Decoder for an empty or cut-off
	// body count as client errors; a wrapped EOF (driver, network) stays a 500.
	case err == io.EOF, err == io.ErrUnexpectedEOF: //nolint:errorlint // identity check on purpose
		return apperr.ErrValidation.Status, errorBody{Code: apperr.ErrValidation.Code, Message: "request body is empty or truncated"}
	}
	return http.StatusInternalServerError, errorBody{Code: "internal", Message: "internal error"}
}
