// Command rfq-inbox-quote-hit-rate-tracker keeps a job shop's enquiries, what
// it quoted for each and what became of the quote.
//
// It listens at up to two addresses. The shop's screens are on -addr, by
// default this computer only. The enquiry form customers fill in is on
// -form-addr, and that address serves nothing else. The tool makes no outbound
// network connection.
package main

import (
	"embed"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/rfq-inbox-quote-hit-rate-tracker/internal/rfq"
)

//go:embed web
var webFiles embed.FS

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "address of the shop's screens; there is no password, so keep it on this computer")
	form := flag.String("form-addr", "", "address of the customers' form, for example 0.0.0.0:8081; empty keeps the form shut")
	data := flag.String("data", "./rfq-inbox-quote-hit-rate-tracker-data.json", "path to the local data file")
	flag.Parse()
	if err := run(*addr, *form, *data); err != nil {
		log.Fatalf("rfq-inbox-quote-hit-rate-tracker: %v", err)
	}
}

func run(addr, form, data string) error {
	store, err := OpenStore(data)
	if err != nil {
		return err
	}
	ui, err := fs.Sub(webFiles, "web")
	if err != nil {
		return err
	}
	shop, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("could not listen on %s: %w", addr, err)
	}
	s := NewServer(store, ui)
	stopped := make(chan error, 2)
	out := log.New(os.Stdout, "", 0)
	out.Printf("RFQ inbox and quote hit-rate tracker")
	out.Printf("  open           http://%s", shop.Addr())
	out.Printf("  data file      %s", store.Path())
	local := rfq.Loopback(shop.Addr().(*net.TCPAddr).IP.String())
	if !local {
		out.Printf("  WARNING        anyone who can reach this address can see your costs and customers: there is no password")
	}
	if form == "" {
		out.Printf("  customer form  shut; add -form-addr 0.0.0.0:8081 to open it")
	} else {
		door, err := net.Listen("tcp", form)
		if err != nil {
			return fmt.Errorf("could not open the customer form on %s: %w", form, err)
		}
		bound := door.Addr().(*net.TCPAddr)
		s.formAddr, s.formURLs = bound.String(), networkURLs(bound)
		out.Printf("  customer form  listening on %s", bound)
		for _, u := range s.formURLs {
			out.Printf("                 %s (on your own network only)", u)
		}
		go func() { stopped <- serve(door, s.Form(), 10*time.Minute) }() // a drawing over a slow phone connection takes minutes
	}
	out.Printf("  stop with Ctrl-C")
	go func() { stopped <- serve(shop, s.Shop(local), time.Minute) }()
	return <-stopped
}

func serve(l net.Listener, h http.Handler, read time.Duration) error {
	server := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: read, WriteTimeout: read + time.Minute, IdleTimeout: 2 * time.Minute}
	return server.Serve(l)
}

// networkURLs lists the addresses other devices on the shop's own network can
// use for a listener that is not limited to this computer.
func networkURLs(bound *net.TCPAddr) []string {
	port := fmt.Sprint(bound.Port)
	if bound.IP.IsLoopback() {
		return nil
	}
	if !bound.IP.IsUnspecified() {
		return []string{"http://" + net.JoinHostPort(bound.IP.String(), port)}
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []string
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsPrivate() {
			out = append(out, "http://"+net.JoinHostPort(n.IP.String(), port))
		}
	}
	return out
}
