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
)

func run() error {
	if len(os.Args) != 2 {
		return errors.New("usage: go run ./examples/decode path/to/qr-image.png")
	}
	file, err := os.Open(os.Args[1])
	if err != nil {
		return errors.New("could not open the image")
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, 8*1024*1024+1))
	if err != nil || len(raw) > 8*1024*1024 {
		return errors.New("image exceeds 8 MiB or could not be read")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	result, err := platonus.DecodeImage(ctx, raw)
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
