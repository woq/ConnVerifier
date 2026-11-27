package main

import (
	"context"
	"flag"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

func main() {
	addr := flag.String("addr", ":9000", "TCP listen address")
	verbose := flag.Bool("verbose", false, "log every connection open and close")
	tcpKeepAlive := flag.Duration("tcp-keepalive", 15*time.Second, "TCP keepalive period; 0 disables")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatalf("listen failed: %v", err)
	}
	log.Printf("echo server listening on %s", listener.Addr())

	var wg sync.WaitGroup

	go func() {
		<-ctx.Done()
		_ = listener.Close()
	}()

	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			log.Printf("accept failed: %v", err)
			continue
		}
		if *tcpKeepAlive > 0 {
			if tc, ok := conn.(*net.TCPConn); ok {
				_ = tc.SetKeepAlive(true)
				_ = tc.SetKeepAlivePeriod(*tcpKeepAlive)
			}
		}
		wg.Add(1)
		go handle(ctx, conn, &wg, *verbose)
	}

	wg.Wait()
	log.Printf("server stopped")
}

func handle(ctx context.Context, conn net.Conn, wg *sync.WaitGroup, verbose bool) {
	defer wg.Done()
	defer conn.Close()
	if verbose {
		log.Printf("connection opened from %s", conn.RemoteAddr())
		defer log.Printf("connection closed from %s", conn.RemoteAddr())
	}

	go func() {
		<-ctx.Done()
		_ = conn.Close()
	}()

	buf := make([]byte, 4096)
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		n, err := conn.Read(buf)
		if n > 0 {
			if _, writeErr := conn.Write(buf[:n]); writeErr != nil {
				log.Printf("echo write error: %v", writeErr)
				return
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if err == io.EOF {
				if verbose {
					log.Printf("remote closed %s", conn.RemoteAddr())
				}
			} else if verbose {
				log.Printf("read error from %s: %v", conn.RemoteAddr(), err)
			}
			return
		}
	}
}
