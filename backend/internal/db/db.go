package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type Client struct {
	Path string
}

func Open(databaseURL string) (*Client, error) {
	dsn, err := normalizeSQLitePath(databaseURL)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(dsn), 0o755); err != nil {
		return nil, err
	}
	return &Client{Path: dsn}, nil
}

func (c *Client) Exec(sql string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sqlite3", "-cmd", ".timeout 30000", c.Path)
	cmd.Stdin = strings.NewReader(sql)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("sqlite exec failed: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (c *Client) QueryJSON(sql string, dest any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sqlite3", "-cmd", ".timeout 30000", "-json", c.Path)
	cmd.Stdin = strings.NewReader(sql)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("sqlite query failed: %w: %s", err, strings.TrimSpace(string(out)))
	}
	trimmed := strings.TrimSpace(string(out))
	if trimmed == "" {
		trimmed = "[]"
	}
	return json.Unmarshal([]byte(trimmed), dest)
}

func (c *Client) QueryText(sql string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sqlite3", "-cmd", ".timeout 30000", c.Path)
	cmd.Stdin = strings.NewReader(sql)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	out, _ := io.ReadAll(stdout)
	errOut, _ := io.ReadAll(stderr)
	if err := cmd.Wait(); err != nil {
		return "", fmt.Errorf("sqlite query failed: %w: %s", err, strings.TrimSpace(string(errOut)))
	}
	return string(out), nil
}

func Quote(value string) string {
	return "'" + strings.ReplaceAll(sanitizeSQLString(value), "'", "''") + "'"
}

func QuoteNullable(value *string) string {
	if value == nil {
		return "NULL"
	}
	return Quote(*value)
}

func Bool(value bool) string {
	if value {
		return "1"
	}
	return "0"
}

func sanitizeSQLString(value string) string {
	return strings.Map(func(r rune) rune {
		if r == 0 {
			return -1
		}
		if r < 32 && r != '\n' && r != '\r' && r != '\t' {
			return ' '
		}
		return r
	}, value)
}

func normalizeSQLitePath(databaseURL string) (string, error) {
	if databaseURL == "" {
		return "", errors.New("empty database url")
	}
	if !strings.HasPrefix(databaseURL, "sqlite") {
		return "", errors.New("only sqlite database url is supported in backend")
	}
	trimmed := strings.TrimPrefix(databaseURL, "sqlite+pysqlite:///")
	trimmed = strings.TrimPrefix(trimmed, "sqlite:///")
	trimmed = strings.TrimPrefix(trimmed, "sqlite://")
	if trimmed == databaseURL {
		parsed, err := url.Parse(databaseURL)
		if err != nil {
			return "", err
		}
		trimmed = parsed.Path
	}
	trimmed, err := url.PathUnescape(trimmed)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(trimmed, "//") {
		trimmed = trimmed[1:]
	}
	return trimmed, nil
}
