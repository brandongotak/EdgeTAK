//go:build !linux

package meshtastic

import (
	"errors"
	"io"
)

// SerialSupported reports whether radios can be used over USB here.
const SerialSupported = false

func openSerial(string) (io.ReadWriteCloser, error) {
	return nil, errors.New("a radio on USB works on Linux; here, connect to the radio over Wi-Fi or Ethernet instead")
}
