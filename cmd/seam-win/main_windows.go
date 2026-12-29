// Seam for Windows: receives keyboard and mouse input from the Mac on its left.
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"seam/internal/client"
	"seam/internal/clip"
	"seam/internal/config"
	"seam/internal/link"
)

func main() {
	mac := flag.String("mac", "", "the Mac's IP address, if it is not found automatically")
	code := flag.String("code", "", "pairing code shown in the Mac's menu bar")
	flag.Parse()
	log.SetFlags(log.Ltime)

	cfg, err := config.Load(config.Config{ShareClipboard: true})
	if err != nil {
		log.Fatalf("reading settings: %v", err)
	}
	if *mac != "" {
		cfg.Mac = *mac
	}
	if *code != "" {
		cfg.Code = *code
	}
	if cfg.Code, err = link.ParseCode(cfg.Code); err != nil {
		cfg.Code = askCode()
	}
	save(cfg)

	disableQuickEdit()
	makeDPIAware()
	inj := &injector{}
	var cb *clip.Syncer
	if cfg.ShareClipboard {
		cb = clip.NewSyncer(newClipboard())
		go cb.Run()
	}
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM) // SIGTERM: window closed
	go func() {
		<-quit
		inj.Restore()
		os.Exit(0)
	}()

	log.Print("Looking for the Mac. Keep this window open; minimising it is fine.")
	last := ""
	for ; ; time.Sleep(time.Second) {
		addr, err := address(cfg)
		if err == nil {
			err = client.Run(addr, cfg.Code, inj, cb, func() {
				last = ""
				log.Printf("Connected to %s. Push the pointer past the Mac's right edge.", addr)
			})
		}
		if errors.Is(err, link.ErrBadCode) {
			fmt.Println("That pairing code does not match the Mac's.")
			cfg.Code = askCode()
			save(cfg)
			continue
		}
		if s := err.Error(); s != last { // say it once, not every second
			last = s
			log.Printf("Not connected: %v. Retrying.", err)
		}
	}
}

func address(cfg config.Config) (string, error) {
	if cfg.Mac != "" {
		return net.JoinHostPort(cfg.Mac, strconv.Itoa(cfg.Port)), nil
	}
	return link.Discover(cfg.Port, 2*time.Second)
}

func askCode() string {
	in := bufio.NewScanner(os.Stdin)
	for {
		fmt.Print("Pairing code from the Mac's menu bar: ")
		if !in.Scan() {
			os.Exit(1)
		}
		code, err := link.ParseCode(in.Text())
		if err == nil {
			return code
		}
		fmt.Println("Not quite:", err)
	}
}

func save(cfg config.Config) {
	if err := config.Save(cfg); err != nil {
		log.Printf("could not save settings: %v", err)
	}
}
