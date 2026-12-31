package main

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

// A loop may name a Docker network for its checks (`checks_network`), so tests can reach services
// such as a test database. Partyline does not create it or attach anything: the person makes it
// with `docker network create --internal <name>` and connects only the services the tests need.
// It must be internal, so a check still has no route to the internet or the host.
var checkNetworkName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

func validCheckNetwork(name string) error {
	if !checkNetworkName.MatchString(name) || name == "host" || name == "bridge" || name == "none" {
		return fmt.Errorf("checks_network must name a user-created internal Docker network (not host, bridge or none)")
	}
	return nil
}

func checkInternalNetwork(docker string, env []string, name string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), containerPreflightTimeout)
	defer cancel()
	c := exec.CommandContext(ctx, docker, "network", "inspect", "--format", "{{.Internal}} {{.ID}}", name)
	c.Env = env
	out, err := c.Output()
	if ctx.Err() != nil {
		return "", fmt.Errorf("docker did not answer within %s; is Docker running?", containerPreflightTimeout)
	}
	if err != nil {
		return "", fmt.Errorf("Docker network %q does not exist; create it with `docker network create --internal %s` and connect the services the tests need", name, name)
	}
	internal, id, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	if internal != "true" {
		return "", fmt.Errorf("Docker network %q is not internal, so checks on it could reach the internet; recreate it with `docker network create --internal %s`", name, name)
	}
	if !regexp.MustCompile(`^[a-f0-9]{12,64}$`).MatchString(id) {
		return "", fmt.Errorf("Docker network %q has no readable ID", name)
	}
	return id, nil
}
