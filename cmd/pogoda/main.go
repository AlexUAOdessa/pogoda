// Команда pogoda — точка входа службы прогноза погоды.
// Читает настройки, строит сводку по городам и выводит её в терминал и/или
// отправляет по почте: один раз (флаг -once или пустое schedule) либо
// многократно в моменты, заданные расписанием в config.yaml.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/robfig/cron/v3"
	"pogoda/internal/config"
	"pogoda/internal/delivery"
	"pogoda/internal/report"
	"pogoda/internal/weather"
)

// main разбирает флаги командной строки и запускает run; при ошибке завершает процесс с кодом 1.
func main() {
	path := flag.String("config", "config.yaml", "путь к файлу настроек")
	once := flag.Bool("once", false, "выполнить одну сводку")
	check := flag.Bool("check-config", false, "проверить настройки и выйти")
	envPath := flag.String("env", "", "файл с переменными KEY=VALUE (по умолчанию smtp.env рядом с конфигом)")
	flag.Parse()
	if *envPath == "" {
		*envPath = filepath.Join(filepath.Dir(*path), "smtp.env")
	}
	// Подгружаем пароль SMTP и другие переменные из файла до проверки настроек.
	if found, err := config.LoadEnvFile(*envPath); err != nil {
		log.Fatalf("файл переменных: %v", err)
	} else if found {
		log.Printf("переменные окружения загружены из %s", *envPath)
	}
	// Основная работа: однократная сводка или служба по расписанию.
	if err := run(*path, *once, *check); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

// run загружает настройки и выполняет сводку один раз либо запускает планировщик
// и ждёт сигнала остановки (Ctrl+C или SIGTERM).
func run(path string, once, check bool) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	// Читаем и проверяем YAML до любых сетевых запросов.
	cfg, err := config.Load(file)
	_ = file.Close()
	if err != nil {
		return fmt.Errorf("настройки: %w", err)
	}
	if check {
		fmt.Println("Настройки корректны.")
		return nil
	}
	// Почта указана, но режим вывода её не использует — предупреждаем, чтобы не ждать писем зря.
	if cfg.Output == "console" && len(cfg.SMTP.To) > 0 {
		log.Print("внимание: smtp.to задан, но output: console — письма не отправляются; укажите output: email или both")
	}

	// Контекст отменяется по Ctrl+C или SIGTERM — так служба корректно останавливается.
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	// Клиент погодных API; общий для всех циклов, чтобы переиспользовать кэш MET Norway.
	source := weather.New(cfg.Weather.Timeout, cfg.Weather.METContact)
	// Один общий замок охватывает запуск при старте и все задания cron.
	var lock sync.Mutex

	// cycle — один цикл рассылки: построить сводку и вывести/отправить её.
	cycle := func() error {
		// Если предыдущая сводка ещё не закончилась, новую пропускаем.
		if !lock.TryLock() {
			log.Print("предыдущая сводка ещё выполняется")
			return nil
		}
		defer lock.Unlock()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// Запрашиваем прогнозы по всем городам и собираем текст сводки.
		body, n := report.Build(ctx, cfg, source, time.Now())
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// Режимы console и both печатают сводку в терминал.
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
		// Режимы email и both отправляют сводку по почте.
		if cfg.Output != "console" {
			if err := delivery.Send(ctx, cfg.SMTP, body); err != nil {
				return fmt.Errorf("отправка сводки: %w", err)
			}
			log.Print("SMTP-сервер принял сводку")
		}
		return nil
	}
	// Без расписания — одна сводка и выход.
	if once || len(cfg.Specs) == 0 {
		return cycle()
	}

	scheduler := cron.New(cron.WithLocation(cfg.Location))
	// logNext пишет в лог ближайший срок, чтобы было видно, что служба работает и ждёт.
	logNext := func() {
		var next time.Time
		for _, e := range scheduler.Entries() {
			if next.IsZero() || (!e.Next.IsZero() && e.Next.Before(next)) {
				next = e.Next
			}
		}
		if !next.IsZero() {
			log.Printf("следующая сводка: %s", next.In(cfg.Location).Format("02.01.2006 15:04 MST"))
		}
	}
	// scheduled — обёртка для cron: ошибки цикла пишутся в лог, служба продолжает работу.
	scheduled := func() {
		if err := cycle(); err != nil && ctx.Err() == nil {
			log.Print(err)
		}
		logNext()
	}
	// Регистрируем по заданию на каждое выражение расписания.
	for _, spec := range cfg.Specs {
		if _, err := scheduler.AddFunc(spec, scheduled); err != nil {
			return err
		}
	}
	// Запускаем планировщик в фоне; задания вызываются в моменты расписания.
	scheduler.Start()
	log.Printf("расписание %q, часовой пояс %s", cfg.Schedule, cfg.Location)
	// Первая сводка всегда выдаётся сразу при запуске, независимо от расписания.
	scheduled()
	// Ждём сигнала остановки, затем дожидаемся завершения выполняющихся заданий.
	<-ctx.Done()
	<-scheduler.Stop().Done()
	return nil
}
