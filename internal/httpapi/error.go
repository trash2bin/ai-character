// Единый формат ошибок API: машинный код, сообщение, идентификатор запроса.
// WriteError не пускает внутренние детали в ответ, DecodeJSON сводит разбор тела к Validation.
package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/trash2bin/ai-character/internal/obs"
)

type Code string

const (
	CodeValidation       Code = "validation"
	CodeUnauthorized     Code = "unauthorized"
	CodeNotFound         Code = "not_found"
	CodeForbidden        Code = "forbidden"
	CodeMethodNotAllowed Code = "method_not_allowed"
	CodeBusy             Code = "busy"
	CodeInternal         Code = "internal"
)

// описывает отказ, который можно показать клиенту: message пишется для человека,
// cause остаётся в логах и в ответ не попадает.
type Error struct {
	Code    Code
	Message string
	cause   error
}

func (e *Error) Error() string { return string(e.Code) + ": " + e.Message }

func (e *Error) Unwrap() error { return e.cause }

func (e *Error) Status() int {
	switch e.Code {
	case CodeValidation:
		return http.StatusBadRequest
	case CodeUnauthorized:
		return http.StatusUnauthorized
	case CodeNotFound:
		return http.StatusNotFound
	case CodeForbidden:
		return http.StatusForbidden
	case CodeMethodNotAllowed:
		return http.StatusMethodNotAllowed
	case CodeBusy:
		return http.StatusConflict
	default:
		return http.StatusInternalServerError
	}
}

// Retryable подсказывает фронту, что запрос имеет смысл повторить: занятость проходит сама.
func (e *Error) Retryable() bool { return e.Code == CodeBusy }

func Validation(message string) *Error {
	return &Error{Code: CodeValidation, Message: message}
}

func Unauthorized(cause error) *Error {
	return &Error{Code: CodeUnauthorized, Message: "требуется идентификация", cause: cause}
}

func NotFound() *Error {
	return &Error{Code: CodeNotFound, Message: "ресурс не найден"}
}

func Forbidden(message string) *Error {
	return &Error{Code: CodeForbidden, Message: message}
}

func MethodNotAllowed() *Error {
	return &Error{Code: CodeMethodNotAllowed, Message: "метод не поддерживается"}
}

func Busy(message string) *Error {
	return &Error{Code: CodeBusy, Message: message}
}

func Internal(cause error) *Error {
	return &Error{Code: CodeInternal, Message: "внутренняя ошибка", cause: cause}
}

// WriteError отвечает телом ошибки; незнакомая ошибка считается внутренней.
func WriteError(w http.ResponseWriter, r *http.Request, log *slog.Logger, err error) {
	var e *Error
	if !errors.As(err, &e) {
		e = Internal(err)
	}
	if e.Code == CodeInternal {
		log.Error("request failed", "code", e.Code, "error", e.cause)
	}
	writeError(w, r, e)
}

func writeError(w http.ResponseWriter, r *http.Request, e *Error) {
	body := errorBody{Error: errorPayload{
		Code:      e.Code,
		Message:   e.Message,
		RequestID: obs.RequestID(r.Context()),
		Retryable: e.Retryable(),
	}}
	WriteJSON(w, e.Status(), body)
}

func WriteJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// DecodeJSON читает тело запроса целиком: мусор и превышение лимита становятся ошибкой валидации.
func DecodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return Validation("тело запроса слишком большое")
		}
		return Validation("некорректный json")
	}
	if dec.More() {
		return Validation("в теле запроса больше одного объекта")
	}
	return nil
}

type errorBody struct {
	Error errorPayload `json:"error"`
}

type errorPayload struct {
	Code      Code   `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
	Retryable bool   `json:"retryable,omitempty"`
}
