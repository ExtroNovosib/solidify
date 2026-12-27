package orders

import (
	"io"
	"net/http"
)

// An explicit layer ban includes data-only uses of the package.
const Success = http.StatusOK

// Embedding ReadCloser adds Close to the consumer's contract.
type Reader interface {
	io.ReadCloser
}
