//go:build !windows && !linux

package main

import (
	"context"
	"errors"
	"log"
)

func runUI(ctx context.Context, eng *engine, bridge *uiBridge, logger *log.Logger) error {
	return errors.New("графический интерфейс поддерживается только в Windows и Linux; используйте --headless")
}

func diagnoseUI() []string {
	return []string{"Графический интерфейс: недоступен на этой ОС"}
}
