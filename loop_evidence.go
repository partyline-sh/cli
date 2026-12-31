package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

type loopEvidence struct {
	Tree  string            `json:"tree"`
	Files map[string]string `json:"files"` // relative path and SHA-256 of a regular file
}

func readAcceptanceEvidence(repo string, rules []loopAcceptance) (map[string]string, []loopCheck) {
	files := make(map[string]string)
	var failures []loopCheck
	for _, a := range rules {
		if a.Kind != "file" {
			continue
		}
		digest, err := acceptanceFileDigest(repo, a.Value)
		if err != nil {
			failures = append(failures, loopCheck{Cmd: "file: " + a.Value, Exit: 1, Tail: err.Error()})
			continue
		}
		files[a.Value] = digest
	}
	return files, failures
}

func acceptanceFileDigest(repo, path string) (string, error) {
	if !filepath.IsLocal(path) {
		return "", fmt.Errorf("outside the checkout")
	}
	root, err := filepath.EvalSymlinks(repo)
	if err != nil {
		return "", fmt.Errorf("checkout unavailable: %w", err)
	}
	file, err := filepath.EvalSymlinks(filepath.Join(root, path))
	if err != nil {
		return "", fmt.Errorf("missing or inaccessible: %w", err)
	}
	rel, err := filepath.Rel(root, file)
	if err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("resolves outside the checkout")
	}
	info, err := os.Stat(file)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "directory", nil
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("must be a regular file")
	}
	input, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer input.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, input); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
