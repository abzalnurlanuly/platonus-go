package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	platonus "github.com/abzalnurlanuly/platonus-go"
	"github.com/abzalnurlanuly/platonus-go/internal/exampleconfig"
)

type account struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type batch struct {
	QR       string    `json:"qr"`
	Accounts []account `json:"accounts"`
}

type outcome struct {
	Index      int                        `json:"index"`
	Result     *platonus.AttendanceResult `json:"result,omitempty"`
	ErrorCode  string                     `json:"error_code,omitempty"`
	DurationMS int64                      `json:"duration_ms"`
}

func one(index int, input account, qr platonus.AttendanceQR) outcome {
	started := time.Now()
	result := outcome{Index: index}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, err := platonus.NewClient(exampleconfig.Config())
	if err == nil {
		defer client.Close()
		err = client.Login(ctx, input.Username, input.Password)
		input = account{}
		if err == nil {
			var attendance platonus.AttendanceResult
			attendance, err = client.Submit(ctx, qr)
			if err == nil {
				result.Result = &attendance
			}
		}
	}
	if err != nil {
		result.ErrorCode = "operation_failed"
		var upstream *platonus.PlatonusError
		if errors.As(err, &upstream) {
			result.ErrorCode = upstream.Code
		}
	}
	result.DurationMS = time.Since(started).Milliseconds()
	return result
}

func run(parallel int) error {
	if parallel < 1 || parallel > 28 {
		return errors.New("parallel must be between 1 and 28")
	}
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, 131073))
	if err != nil || len(raw) > 131072 {
		return errors.New("batch JSON exceeds 128 KiB or could not be read")
	}
	if _, err = platonus.DecodeStrictJSON(raw); err != nil {
		return errors.New("invalid batch JSON")
	}
	var input batch
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&input); err != nil || len(input.Accounts) < 1 || len(input.Accounts) > 28 {
		return errors.New("provide qr and 1 through 28 accounts")
	}
	for i := range raw {
		raw[i] = 0
	}
	qr, err := platonus.ParseQR(input.QR)
	if err != nil {
		return err
	}
	results := make([]outcome, len(input.Accounts))
	jobs := make(chan int)
	var workers sync.WaitGroup
	for worker := 0; worker < parallel; worker++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for index := range jobs {
				results[index] = one(index+1, input.Accounts[index], qr)
				input.Accounts[index] = account{}
			}
		}()
	}
	for index := range input.Accounts {
		jobs <- index
	}
	close(jobs)
	workers.Wait()
	return json.NewEncoder(os.Stdout).Encode(results)
}

func main() {
	parallel := flag.Int("parallel", 4, "maximum concurrent independent clients (1..28)")
	flag.Parse()
	if err := run(*parallel); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
