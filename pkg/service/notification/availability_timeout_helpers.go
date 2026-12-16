package notification

import (
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// isPreconditionFailed reports whether a Firestore write was refused because
// the document changed after it was read.
func isPreconditionFailed(err error) bool {
	s, ok := status.FromError(err)
	return ok && (s.Code() == codes.FailedPrecondition || s.Code() == codes.Aborted)
}
