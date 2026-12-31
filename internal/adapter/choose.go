package adapter

import (
	"errors"
	"fmt"
	"strings"
)

// Find returns the adapter with the given name.
func Find(adapters []Adapter, name string) (Adapter, error) {
	for _, a := range adapters {
		if a.Name() == name {
			return a, nil
		}
	}
	return nil, fmt.Errorf("%s projects are not supported yet, only: %s", name, names(adapters))
}

// Detect returns the one adapter that recognises the project in dir. It is an
// error if none does or if several do, because guessing could test the wrong
// half of a project.
func Detect(adapters []Adapter, dir string) (Adapter, error) {
	var found []Adapter
	for _, a := range adapters {
		if a.Detect(dir) {
			found = append(found, a)
		}
	}
	switch len(found) {
	case 0:
		return nil, fmt.Errorf("no supported project found in %s (looked for: %s)", dir, names(adapters))
	case 1:
		return found[0], nil
	default:
		return nil, errors.New("found more than one kind of project, choose one with --lang: " + names(found))
	}
}

// names joins the adapters' names for use in a message.
func names(adapters []Adapter) string {
	list := make([]string, len(adapters))
	for i, a := range adapters {
		list[i] = a.Name()
	}
	return strings.Join(list, ", ")
}
