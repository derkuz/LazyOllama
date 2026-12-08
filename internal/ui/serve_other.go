//go:build !windows

package ui

import (
	"bytes"
	"fmt"
	"os/exec"
	"strings"
)

func launchOllama(bin string) (<-chan error, error) {
	cmd := exec.Command(bin, "serve")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exit := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		if err != nil {
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				msg = err.Error()
			}
			exit <- fmt.Errorf("%s", msg)
			return
		}
		exit <- nil
	}()
	return exit, nil
}
