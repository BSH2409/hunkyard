package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// availablePorts reads ~/.hunkyard/available-ports: the only ports the
// reviewer's browser can reach, such as those a container publishes, one per
// line with # comments. It is empty when the machine has no such limit.
func availablePorts() ([]int, error) {
	root := hunkyardStateRoot()
	if root == "" {
		return nil, nil
	}
	path := filepath.Join(root, "available-ports")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ports []int
	for line := range strings.Lines(string(data)) {
		text, _, _ := strings.Cut(line, "#")
		if text = strings.TrimSpace(text); text == "" {
			continue
		}
		port, err := strconv.Atoi(text)
		if err != nil || port < 1 || port > 65535 {
			return nil, fmt.Errorf("%s: invalid port %q", path, text)
		}
		ports = append(ports, port)
	}
	return ports, nil
}

// bindAvailablePort listens on the first free port of ports, trying the
// preferred one first. A review with a companion server also needs the next
// port to be free and listed.
func bindAvailablePort(host string, preferred int, ports []int, needsCompanion bool) (net.Listener, error) {
	candidates := slices.Clone(ports)
	if i := slices.Index(candidates, preferred); i > 0 {
		candidates = slices.Insert(slices.Delete(candidates, i, i+1), 0, preferred)
	}
	for _, port := range candidates {
		if needsCompanion && (!slices.Contains(ports, port+1) || !portIsFree(host, port+1)) {
			continue
		}
		if listener, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port))); err == nil {
			return listener, nil
		}
	}
	if needsCompanion {
		return nil, errors.New("no two neighbouring ports in ~/.hunkyard/available-ports are free; stop a review or pass --port")
	}
	return nil, errors.New("every port in ~/.hunkyard/available-ports is in use; stop a review or pass --port")
}

func portIsFree(host string, port int) bool {
	listener, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return false
	}
	listener.Close()
	return true
}
