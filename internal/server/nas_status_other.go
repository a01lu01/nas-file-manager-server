//go:build !linux

package server

func newNASStatusSource(_ []nasVolumeTarget) func() nasStatusObservation {
	return func() nasStatusObservation { return nasStatusObservation{} }
}
