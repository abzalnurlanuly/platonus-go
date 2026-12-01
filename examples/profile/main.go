package main

import (
	"context"
	"encoding/json"
	"fmt"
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
	profile, err := client.GetProfile(ctx)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{
		"name": profile.Name, "first_name": profile.FirstName, "last_name": profile.LastName,
		"full_name": profile.FullName, "patronymic": profile.Patronymic,
		"student_id": profile.StudentID, "person_type": profile.PersonType,
	})
}

func main() {
	if err := run(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
