package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func Test_run(t *testing.T) {
	dir := t.TempDir()

	err := os.CopyFS(dir, os.DirFS(filepath.Join("testdata", "input")))
	if err != nil {
		t.Fatal(err)
	}

	err = run(dir, "./client", "Client", map[string]bool{"Init": true})
	require.NoError(t, err)

	got, err := os.ReadFile(filepath.Join(dir, "client", "client.go"))
	require.NoError(t, err)

	want, err := os.ReadFile(filepath.Join("testdata", "expected", "client.go"))
	require.NoError(t, err)

	assert.Equal(t, string(want), string(got))
}
