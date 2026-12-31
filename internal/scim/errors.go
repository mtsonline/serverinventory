package scim

import (
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Error is an answer of the interface (RFC 7644, 3.12). The provider shows
// Detail in its own log, so it is English and says what to do.
type Error struct {
	Status int
	Type   string // scimType, only for 400 and 409
	Detail string
}

func (e *Error) Error() string { return e.Detail }

func bad(kind, detail string) *Error  { return &Error{http.StatusBadRequest, kind, detail} }
func conflict(detail string) *Error   { return &Error{http.StatusConflict, "uniqueness", detail} }
func badValue(detail string) *Error   { return bad("invalidValue", detail) }
func badFilter(detail string) *Error  { return bad("invalidFilter", detail) }
func missingOne(detail string) *Error { return &Error{http.StatusNotFound, "", detail} }

var (
	errToken     = &Error{http.StatusUnauthorized, "", "The bearer token is missing, unknown or expired."}
	errOff       = &Error{http.StatusForbidden, "", "SCIM is switched off in the administration."}
	errLastAdmin = &Error{http.StatusForbidden, "", "Refused: nobody would be left who can administer this application."}
	errNoUser    = missingOne("There is no such user.")
	errNoGroup   = missingOne("There is no such group.")
)

// line: a text in one line without control characters, at most max characters.
func line(v string, max int) bool {
	return utf8.ValidString(v) && utf8.RuneCountInString(v) <= max && !strings.ContainsFunc(v, unicode.IsControl)
}
