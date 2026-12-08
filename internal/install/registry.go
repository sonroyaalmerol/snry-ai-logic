package install

import (
	"errors"
	"fmt"
)

var ErrUnknownTarget = errors.New("unknown target")

type Target interface {
	Name() string
	Resolve(env Env) (TargetRecord, error)
	Plan(env Env, opts Options, rec TargetRecord) ([]Op, error)
}

func Targets() []Target {
	return []Target{Pi{}}
}

func Lookup(name string) (Target, error) {
	for _, t := range Targets() {
		if t.Name() == name {
			return t, nil
		}
	}
	return nil, fmt.Errorf("%w %q", ErrUnknownTarget, name)
}

func Names() []string {
	names := make([]string, 0, len(Targets()))
	for _, t := range Targets() {
		names = append(names, t.Name())
	}
	return names
}
