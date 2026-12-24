package hats

import (
	"errors"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatshome"
)

func hatshomeNewHat(name, class string) hatshome.NewHat {
	return hatshome.NewHat{Name: name, Label: "", Color: "", Class: class}
}

func kindOf(err error) string {
	switch {
	case errors.Is(err, hatshome.ErrStale):
		return "stale"
	case errors.Is(err, hatshome.ErrInvalid):
		return "invalid"
	case errors.Is(err, hatshome.ErrUnknownHat):
		return "unknown"
	case errors.Is(err, hatshome.ErrRefused):
		return "refused"
	}
	return "other"
}
