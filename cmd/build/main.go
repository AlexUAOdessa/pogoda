// Команда build собирает приложение для заданной ОС и архитектуры и при
// необходимости создаёт ZIP выпуска (бинарник, config.yaml, README.md).
// Используется makefile, но работает и без GNU Make.
package main

import (
	"archive/zip"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
)

// main разбирает флаги -os, -arch, -zip, -clean и запускает run.
func main() {
	targetOS := flag.String("os", runtime.GOOS, "GOOS")
	arch := flag.String("arch", runtime.GOARCH, "GOARCH")
	pack := flag.Bool("zip", false, "собрать ZIP выпуска")
	clean := flag.Bool("clean", false, "удалить файлы сборки")
	flag.Parse()
	// Сборка, упаковка или очистка в зависимости от флагов.
	if err := run(*targetOS, *arch, *pack, *clean); err != nil {
		log.Fatal(err)
	}
}

// run удаляет старые сборки (clean) либо собирает бинарник в каталог build
// и, если pack, упаковывает его в ZIP.
func run(targetOS, arch string, pack, clean bool) error {
	valid := regexp.MustCompile(`^[a-z0-9]+$`)
	if !valid.MatchString(targetOS) || !valid.MatchString(arch) {
		return errors.New("некорректная платформа")
	}
	if clean {
		matches, err := filepath.Glob("build/pogoda-*")
		if err != nil {
			return err
		}
		for _, match := range matches {
			info, err := os.Lstat(match)
			if err != nil {
				return err
			}
			if info.Mode().IsRegular() {
				if err = os.Remove(match); err != nil {
					return err
				}
			}
		}
		return nil
	}
	stem := "pogoda-" + targetOS + "-" + arch
	binary := filepath.Join("build", stem)
	if targetOS == "windows" {
		binary += ".exe"
	}
	if err := os.MkdirAll("build", 0755); err != nil {
		return err
	}
	// Кросс-компиляция без CGO, без отладочной информации и путей сборки.
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", binary, "./cmd/pogoda")
	cmd.Env = append(os.Environ(), "GOOS="+targetOS, "GOARCH="+arch, "CGO_ENABLED=0")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}
	fmt.Println(binary)
	if !pack {
		return nil
	}
	// Упаковываем бинарник вместе с настройками и описанием.
	return writeZip(filepath.Join("build", stem+".zip"), []string{binary, "config.yaml", "README.md"})
}

// writeZip создаёт ZIP-архив target из files. Архив пишется во временный файл
// и переименовывается в конце, чтобы при сбое не остался повреждённый ZIP.
func writeZip(target string, files []string) (err error) {
	temp, err := os.CreateTemp(filepath.Dir(target), "pogoda-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	zw := zip.NewWriter(temp)
	for _, path := range files {
		// Добавляем очередной файл в архив.
		if err = add(zw, path); err != nil {
			return err
		}
	}
	if err = zw.Close(); err != nil {
		return err
	}
	if err = temp.Close(); err != nil {
		return err
	}
	if err = os.Rename(temp.Name(), target); err != nil {
		return err
	}
	fmt.Println(target)
	return nil
}

// add добавляет файл path в архив под его коротким именем со сжатием Deflate.
func add(zw *zip.Writer, path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	h, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	h.Name, h.Method = filepath.Base(path), zip.Deflate
	dst, err := zw.CreateHeader(h)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, file)
	return err
}
