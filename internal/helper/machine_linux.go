package helper

import "os"

func machineID() (string, error) {
	b, err := os.ReadFile("/etc/machine-id")
	return string(b), err
}
