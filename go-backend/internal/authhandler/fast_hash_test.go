package authhandler

import "github.com/justrag/go-backend/internal/localauth"

func init() { localauth.UseFastHashInTests() }
