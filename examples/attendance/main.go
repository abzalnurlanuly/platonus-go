package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	platonus "github.com/abzalnurlanuly/platonus-go"
	"github.com/abzalnurlanuly/platonus-go/internal/exampleconfig"
)

func run() error {
	username, password, err := exampleconfig.Credentials()
	if err != nil {
		return err
	}
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, 16385))
	if err != nil || len(raw) > 16384 {
		return errors.New("read a supported QR JSON from stdin (maximum 16 KiB)")
	}
	qr, err := platonus.ParseQR(string(raw))
	if err != nil {
		return err
	}
	client, err := platonus.NewClient(exampleconfig.Config())
	if err != nil {
		return err
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err = client.Login(ctx, username, password); err != nil {
		return err
	}
	result, err := client.Submit(ctx, qr)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}

func main() {
	if err := run(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
