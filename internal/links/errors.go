package links

import (
	"errors"
	"fmt"
)

var (
	ErrNotFound      = errors.New("link not found")
	ErrCodeTaken     = errors.New("code already in use")
	ErrInvalidInput  = errors.New("invalid input")
	ErrInvalidCode   = fmt.Errorf("%w: code must be 1-%d letters, digits, '-' or '_'", ErrInvalidInput, maxCodeLength)
	ErrReservedCode  = fmt.Errorf("%w: code is reserved", ErrInvalidInput)
	ErrBundleFull    = errors.New("bundle has the maximum number of files")
	ErrFileTooLarge  = errors.New("file is larger than the limit")
	ErrLocked        = errors.New("bundle is password protected")
	ErrWrongPassword = errors.New("wrong password")

	ErrGone          = errors.New("link no longer available")
	ErrDisabled      = fmt.Errorf("%w: disabled", ErrGone)
	ErrExpired       = fmt.Errorf("%w: expired", ErrGone)
	ErrDownloadLimit = fmt.Errorf("%w: download limit reached", ErrGone)
)
