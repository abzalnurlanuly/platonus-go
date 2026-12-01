package exampleconfig

import (
	"errors"
	"os"
	"strconv"

	platonus "github.com/abzalnurlanuly/platonus-go"
)

func Config() platonus.ClientConfig {
	origin, mini := os.Getenv("PLATONUS_ORIGIN"), os.Getenv("PLATONUS_MINIAPP_ORIGIN")
	language := 1
	if n, err := strconv.Atoi(os.Getenv("PLATONUS_LANGUAGE")); err == nil {
		language = n
	}
	return platonus.ClientConfig{Origin: origin, MiniappOrigin: mini, Language: language, CAFile: os.Getenv("PLATONUS_CA_FILE")}
}

func Credentials() (string, string, error) {
	username, password := os.Getenv("PLATONUS_USERNAME"), os.Getenv("PLATONUS_PASSWORD")
	if username == "" || password == "" {
		return "", "", errors.New("set PLATONUS_USERNAME and PLATONUS_PASSWORD")
	}
	return username, password, nil
}
