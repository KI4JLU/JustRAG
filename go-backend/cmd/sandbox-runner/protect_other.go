//go:build !linux

package main

import "errors"

func protectProcess() error { return errors.New("only supported on linux") }
