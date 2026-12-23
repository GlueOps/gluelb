// load opens many HTTPS connections through an edge, keeps them open, and uses every one of them until the time is up.
//
//	load <ip:port> <hostname> <connections> <seconds>
package main

import (
	"bufio"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

func main() {
	addr, host := os.Args[1], os.Args[2]
	n, _ := strconv.Atoi(os.Args[3])
	secs, _ := strconv.Atoi(os.Args[4])
	var open, failedOpen, dropped, requests atomic.Int64
	var mu sync.Mutex
	var times []time.Duration
	var wg sync.WaitGroup
	slots := make(chan struct{}, 200) // handshakes at once
	allOpen := make(chan struct{})
	var opened sync.WaitGroup
	start := time.Now()
	req := "GET / HTTP/1.1\r\nHost: " + host + "\r\n\r\n"
	for range n {
		wg.Add(1)
		opened.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			d := net.Dialer{Timeout: 20 * time.Second}
			c, err := tls.DialWithDialer(&d, "tcp4", addr, &tls.Config{ServerName: host, InsecureSkipVerify: true, NextProtos: []string{"http/1.1"}})
			<-slots
			opened.Done()
			if err != nil {
				if failedOpen.Add(1) <= 3 {
					fmt.Println("open:", err)
				}
				return
			}
			defer c.Close()
			open.Add(1)
			<-allOpen
			end := time.Now().Add(time.Duration(secs) * time.Second)
			r := bufio.NewReader(c)
			for time.Now().Before(end) {
				t := time.Now()
				c.SetDeadline(t.Add(20 * time.Second))
				io.WriteString(c, req)
				resp, err := http.ReadResponse(r, nil)
				if err == nil {
					_, err = io.Copy(io.Discard, resp.Body)
				}
				if err != nil || resp.StatusCode != 200 {
					if dropped.Add(1) <= 3 {
						fmt.Println("use:", err)
					}
					return
				}
				requests.Add(1)
				mu.Lock()
				times = append(times, time.Since(t))
				mu.Unlock()
				time.Sleep(5 * time.Second)
			}
		}()
	}
	opened.Wait()
	took := time.Since(start)
	fmt.Println("holding")
	close(allOpen)
	wg.Wait()
	slices.Sort(times)
	at := func(p float64) time.Duration {
		if len(times) == 0 {
			return 0
		}
		return times[int(float64(len(times)-1)*p)].Round(100 * time.Microsecond)
	}
	fmt.Printf("opened=%d failed_open=%d dropped=%d requests=%d open_rate=%.0f/s median=%v p99=%v\n",
		open.Load(), failedOpen.Load(), dropped.Load(), requests.Load(), float64(open.Load())/took.Seconds(), at(.5), at(.99))
}
