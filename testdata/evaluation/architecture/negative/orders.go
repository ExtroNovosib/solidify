package orders

import (
	"io"
	"net/http/httptest"
)

// An exact ban does not match a subpackage or a transitive dependency.
var NewRecorder = httptest.NewRecorder

// The resolved method set is exactly the allowed set.
type Reader interface {
	io.Reader
}
