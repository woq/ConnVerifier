package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const pingPayload = "PING"

type RateLimiter struct {
	tokens chan struct{}
}

func newRateLimiter(ctx context.Context, rate int) *RateLimiter {
	if rate <= 0 {
		return nil
	}

	// One token per tick until the tick would be finer than 10ms.
	// Faster rates refill a batch each 10ms so the bucket still averages `rate` per second.
	tick := time.Second / time.Duration(rate)
	burst := 1
	if tick < 10*time.Millisecond {
		tick = 10 * time.Millisecond
		burst = rate / 100
		if burst < 1 {
			burst = 1
		}
	}

	rl := &RateLimiter{tokens: make(chan struct{}, rate)}
	for i := 0; i < rate; i++ {
		rl.tokens <- struct{}{}
	}

	go func() {
		ticker := time.NewTicker(tick)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				for i := 0; i < burst; i++ {
					select {
					case rl.tokens <- struct{}{}:
					default:
					}
				}
			}
		}
	}()

	return rl
}

func (rl *RateLimiter) Wait(ctx context.Context) bool {
	if rl == nil {
		return true
	}
	select {
	case <-ctx.Done():
		return false
	case <-rl.tokens:
		return true
	}
}

type Slot struct {
	id      int
	backoff time.Duration
}

type Config struct {
	address           string
	targetConnections int
	startRate         int
	dialLimiter       *RateLimiter
	heartbeat         time.Duration
	dialTimeout       time.Duration
	ioTimeout         time.Duration
	minBackoff        time.Duration
	maxBackoff        time.Duration
	tcpKeepAlive      time.Duration
}

type Stats struct {
	connections       uint64
	dialErrors        uint64
	dropouts          uint64
	reconnects        uint64
	heartbeatsSent    uint64
	heartbeatsAck     uint64
	activeConnections int64
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	addr := flag.String("addr", "127.0.0.1:9000", "server address")
	clients := flag.Int("clients", 1000, "target number of concurrent connections")
	startRate := flag.Int("start-rate", 100, "max new connections started per second")
	heartbeat := flag.Duration("heartbeat", 30*time.Second, "heartbeat interval (PING every N seconds)")
	dialTimeout := flag.Duration("dial-timeout", 5*time.Second, "TCP dial timeout")
	ioTimeout := flag.Duration("io-timeout", 5*time.Second, "IO deadline for heartbeat traffic")
	minBackoff := flag.Duration("min-backoff", 500*time.Millisecond, "initial reconnect backoff")
	maxBackoff := flag.Duration("max-backoff", time.Minute, "maximum reconnect backoff")
	tcpKeepAlive := flag.Duration("tcp-keepalive", 15*time.Second, "TCP keepalive period; 0 disables")
	flag.Parse()

	cfg := Config{
		address:           *addr,
		targetConnections: *clients,
		startRate:         *startRate,
		dialLimiter:       newRateLimiter(ctx, *startRate),
		heartbeat:         *heartbeat,
		dialTimeout:       *dialTimeout,
		ioTimeout:         *ioTimeout,
		minBackoff:        *minBackoff,
		maxBackoff:        *maxBackoff,
		tcpKeepAlive:      *tcpKeepAlive,
	}

	if cfg.minBackoff <= 0 {
		cfg.minBackoff = 250 * time.Millisecond
	}
	if cfg.maxBackoff < cfg.minBackoff {
		cfg.maxBackoff = cfg.minBackoff
	}

	log.Printf("starting client: target %d connections, heartbeat %s, server %s",
		cfg.targetConnections, cfg.heartbeat, cfg.address)

	stats := &Stats{}
	go reportStats(ctx, cfg, stats)

	if cfg.targetConnections <= 0 {
		log.Printf("target connections must be positive")
		return
	}

	var wg sync.WaitGroup

	initialBackoff := cfg.minBackoff
	if initialBackoff <= 0 {
		initialBackoff = 250 * time.Millisecond
	}

	readySlots := make(chan *Slot, cfg.targetConnections)
	for i := 0; i < cfg.targetConnections; i++ {
		readySlots <- &Slot{id: i + 1, backoff: initialBackoff}
	}

	go connectionManager(ctx, cfg, stats, readySlots, &wg)

	<-ctx.Done()
	log.Printf("shutting down...")
	wg.Wait()
}

func connectionManager(ctx context.Context, cfg Config, stats *Stats, readySlots chan *Slot, wg *sync.WaitGroup) {
	for {
		select {
		case <-ctx.Done():
			return
		case slot := <-readySlots:
			if slot == nil {
				continue
			}
			if cfg.dialLimiter != nil && !cfg.dialLimiter.Wait(ctx) {
				return
			}
			wg.Add(1)
			go runSlot(ctx, slot, cfg, stats, readySlots, wg)
		}
	}
}

func runSlot(ctx context.Context, slot *Slot, cfg Config, stats *Stats, readySlots chan *Slot, wg *sync.WaitGroup) {
	defer wg.Done()
	if ctx.Err() != nil {
		return
	}

	ping := []byte(pingPayload)
	response := make([]byte, len(ping))

	conn, err := dialWithStats(cfg, stats)
	if err != nil {
		slot.backoff = withJitter(increaseBackoff(slot.backoff, cfg.maxBackoff))
		scheduleSlot(ctx, slot, slot.backoff, readySlots)
		return
	}

	atomic.AddInt64(&stats.activeConnections, 1)
	start := time.Now()
	err = maintain(ctx, conn, cfg, ping, response, stats)
	atomic.AddInt64(&stats.activeConnections, -1)
	conn.Close()

	if ctx.Err() != nil {
		return
	}

	atomic.AddUint64(&stats.dropouts, 1)
	atomic.AddUint64(&stats.reconnects, 1)

	duration := time.Since(start)
	if duration >= cfg.heartbeat {
		slot.backoff = withJitter(cfg.minBackoff)
	} else {
		slot.backoff = withJitter(increaseBackoff(slot.backoff, cfg.maxBackoff))
	}

	scheduleSlot(ctx, slot, slot.backoff, readySlots)
}

func scheduleSlot(ctx context.Context, slot *Slot, delay time.Duration, readySlots chan *Slot) {
	if ctx.Err() != nil {
		return
	}

	if delay <= 0 {
		select {
		case readySlots <- slot:
		case <-ctx.Done():
		}
		return
	}

	timer := time.NewTimer(delay)
	select {
	case <-timer.C:
	case <-ctx.Done():
		timer.Stop()
		return
	}

	select {
	case readySlots <- slot:
	case <-ctx.Done():
	}
}

func dialWithStats(cfg Config, stats *Stats) (net.Conn, error) {
	conn, err := net.DialTimeout("tcp", cfg.address, cfg.dialTimeout)
	if err != nil {
		atomic.AddUint64(&stats.dialErrors, 1)
		return nil, err
	}
	atomic.AddUint64(&stats.connections, 1)
	if cfg.tcpKeepAlive > 0 {
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.SetKeepAlive(true)
			_ = tc.SetKeepAlivePeriod(cfg.tcpKeepAlive)
		}
	}
	return conn, nil
}

func maintain(ctx context.Context, conn net.Conn, cfg Config, ping, response []byte, stats *Stats) error {
	ticker := time.NewTicker(cfg.heartbeat)
	defer ticker.Stop()

	if err := sendHeartbeat(conn, cfg, ping, response, stats); err != nil {
		return err
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := sendHeartbeat(conn, cfg, ping, response, stats); err != nil {
				return err
			}
		}
	}
}

func sendHeartbeat(conn net.Conn, cfg Config, ping, response []byte, stats *Stats) error {
	deadline := time.Now().Add(cfg.ioTimeout)
	if err := conn.SetWriteDeadline(deadline); err != nil {
		return err
	}
	if _, err := conn.Write(ping); err != nil {
		return err
	}

	atomic.AddUint64(&stats.heartbeatsSent, 1)

	if err := conn.SetReadDeadline(deadline); err != nil {
		return err
	}
	if _, err := io.ReadFull(conn, response[:len(ping)]); err != nil {
		return err
	}
	if !bytes.Equal(response[:len(ping)], ping) {
		return fmt.Errorf("unexpected heartbeat response")
	}

	atomic.AddUint64(&stats.heartbeatsAck, 1)
	return nil
}

func withJitter(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	span := int64(d) / 5
	if span <= 0 {
		return d
	}
	delta := time.Duration(rand.Int63n(span))
	if rand.Intn(2) == 0 {
		return d + delta
	}
	return d - delta
}

func increaseBackoff(current, maximum time.Duration) time.Duration {
	if current <= 0 {
		current = 100 * time.Millisecond
	}
	current *= 2
	if current > maximum {
		return maximum
	}
	return current
}

func reportStats(ctx context.Context, cfg Config, stats *Stats) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			active := atomic.LoadInt64(&stats.activeConnections)
			connected := atomic.LoadUint64(&stats.connections)
			drops := atomic.LoadUint64(&stats.dropouts)
			heartbeats := atomic.LoadUint64(&stats.heartbeatsSent)
			ack := atomic.LoadUint64(&stats.heartbeatsAck)
			dials := atomic.LoadUint64(&stats.dialErrors)
			reconnects := atomic.LoadUint64(&stats.reconnects)
			log.Printf("stats target=%d active=%d connected=%d drops=%d heartbeats=%d ack=%d dials=%d reconnects=%d",
				cfg.targetConnections,
				active,
				connected,
				drops,
				heartbeats,
				ack,
				dials,
				reconnects,
			)
		}
	}
}
