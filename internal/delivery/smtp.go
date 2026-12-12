// Пакет delivery отправляет UTF-8 сводку по SMTP поверх TLS.
// Поддерживаются неявный TLS (обычно порт 465) и STARTTLS (обычно порт 587);
// незашифрованная отправка не допускается.
package delivery

import (
	"context"
	"crypto/tls"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/smtp"
	"os"
	"strconv"
	"strings"
	"time"

	"pogoda/internal/config"
)

// Send отправляет body письмом получателям s.To. Вся отправка ограничена 30 секундами
// и прерывается при отмене ctx.
func Send(ctx context.Context, s config.SMTP, body string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	addr := net.JoinHostPort(s.Host, strconv.Itoa(s.Port))
	secure := &tls.Config{ServerName: s.Host, MinVersion: tls.VersionTLS12}
	// Открываем TCP-соединение с SMTP-сервером.
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("подключение к SMTP: %w", err)
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if err = conn.SetDeadline(deadline); err != nil {
		return err
	}
	// При отмене контекста закрываем соединение, чтобы прервать зависшие операции.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	wire := conn
	// Режим tls: шифрование с первого байта.
	if s.Security == "tls" {
		encrypted := tls.Client(conn, secure)
		if err = encrypted.HandshakeContext(ctx); err != nil {
			return fmt.Errorf("SMTP TLS: %w", err)
		}
		wire = encrypted
	}
	// SMTP-клиент поверх готового соединения.
	client, err := smtp.NewClient(wire, s.Host)
	if err != nil {
		return err
	}
	defer client.Close()
	// Режим starttls: переход на шифрование после приветствия сервера.
	if s.Security == "starttls" {
		if err = client.StartTLS(secure); err != nil {
			return fmt.Errorf("SMTP STARTTLS: %w", err)
		}
	}
	// Аутентификация, только если задан логин; пароль берём из переменной окружения.
	if s.Username != "" {
		if err = client.Auth(smtp.PlainAuth("", s.Username, os.Getenv(s.PasswordEnv), s.Host)); err != nil {
			return fmt.Errorf("SMTP-аутентификация отклонена")
		}
	}
	// Конверт письма: отправитель и получатели.
	if err = client.Mail(s.From); err != nil {
		return err
	}
	for _, to := range s.To {
		if err = client.Rcpt(to); err != nil {
			return err
		}
	}
	// Начинаем передачу тела письма.
	w, err := client.Data()
	if err != nil {
		return err
	}
	header := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n",
		s.From, strings.Join(s.To, ", "), mime.QEncoding.Encode("UTF-8", "Сводка погоды"), time.Now().Format(time.RFC1123Z))
	if _, err = w.Write([]byte(header)); err != nil {
		return err
	}
	// Тело в quoted-printable, чтобы кириллица дошла без искажений.
	encoder := quotedprintable.NewWriter(w)
	if _, err = encoder.Write([]byte(body)); err != nil {
		return err
	}
	if err = encoder.Close(); err != nil {
		return err
	}
	if err = w.Close(); err != nil {
		return err
	}
	// Сервер подтвердил приём сообщения. Сбой при QUIT не повод слать его повторно.
	_ = client.Quit()
	return nil
}
