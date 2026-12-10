package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/robfig/cron/v3"
	"pogoda/internal/config"
	"pogoda/internal/delivery"
	"pogoda/internal/report"
	"pogoda/internal/weather"
)

func main() {
	path := flag.String("config", "config.yaml", "путь к файлу настроек")
	once := flag.Bool("once", false, "выполнить одну сводку")
	check := flag.Bool("check-config", false, "проверить настройки и выйти")
	flag.Parse()
	if err := run(*path, *once, *check); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run(path string, once, check bool) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	cfg, err := config.Load(file)
	_ = file.Close()
	if err != nil {
		return fmt.Errorf("настройки: %w", err)
	}
	if check {
		fmt.Println("Настройки корректны.")
		return nil
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	source := weather.New(cfg.Weather.Timeout, cfg.Weather.METContact)
	// Один общий замок охватывает запуск при старте и все задания cron.
	var lock sync.Mutex
	cycle := func() error {
		if !lock.TryLock() {
			log.Print("предыдущая сводка ещё выполняется")
			return nil
		}
		defer lock.Unlock()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		body, n := report.Build(ctx, cfg, source, time.Now())
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if cfg.Output != "email" {
			if _, err := fmt.Print(body); err != nil {
				return err
			}
		}
		if n == 0 {
			if cfg.Output == "email" {
				log.Print(body)
			}
			return errors.New("прогноз недоступен для всех городов")
		}
		if cfg.Output != "console" {
			if err := delivery.Send(ctx, cfg.SMTP, body); err != nil {
				return fmt.Errorf("отправка сводки: %w", err)
			}
			log.Print("SMTP-сервер принял сводку")
		}
		return nil
	}
	if once || cfg.Schedule == "" {
		return cycle()
	}

	scheduled := func() {
		if err := cycle(); err != nil && ctx.Err() == nil {
			log.Print(err)
		}
	}
	scheduler := cron.New(cron.WithLocation(cfg.Location))
	if _, err := scheduler.AddFunc(cfg.Schedule, scheduled); err != nil {
		return err
	}
	scheduler.Start()
	log.Printf("расписание %q, часовой пояс %s", cfg.Schedule, cfg.Location)
	if cfg.RunOnStart {
		scheduled()
	}
	<-ctx.Done()
	<-scheduler.Stop().Done()
	return nil
}
