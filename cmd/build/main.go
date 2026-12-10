// Команда build собирает приложение и при необходимости создаёт ZIP выпуска.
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

func main() {
	targetOS := flag.String("os", runtime.GOOS, "GOOS")
	arch := flag.String("arch", runtime.GOARCH, "GOARCH")
	pack := flag.Bool("zip", false, "собрать ZIP выпуска")
	clean := flag.Bool("clean", false, "удалить файлы сборки")
	flag.Parse()
	if err := run(*targetOS, *arch, *pack, *clean); err != nil {
		log.Fatal(err)
	}
}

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
	return writeZip(filepath.Join("build", stem+".zip"), []string{binary, "config.yaml", "README.md"})
}

func writeZip(target string, files []string) (err error) {
	temp, err := os.CreateTemp(filepath.Dir(target), "pogoda-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	zw := zip.NewWriter(temp)
	for _, path := range files {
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
