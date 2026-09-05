package app4splitus

import (
	"context"
	"errors"
)

type WriterID string

const WriterSplitus WriterID = "splitus"

var ErrWriterDisabled = errors.New("splitus mutation writer is disabled")

type WriterLease interface {
	Release(context.Context) error
}

type WriterGate interface {
	Enter(context.Context, WriterID, string) (WriterLease, error)
}

type activeWriterGate struct{}

func (activeWriterGate) Enter(_ context.Context, writer WriterID, operation string) (WriterLease, error) {
	if writer != WriterSplitus || operation == "" {
		return nil, ErrWriterDisabled
	}
	return noOpWriterLease{}, nil
}

type noOpWriterLease struct{}

func (noOpWriterLease) Release(context.Context) error { return nil }
