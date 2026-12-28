// Package smtpfixture is used exclusively by acceptance tests, never by the application server.
package smtpfixture

import (
	"bufio"
	"crypto/tls"
	"io"
	"net"
	"net/textproto"
	"strings"
	"sync"
)

type Server struct {
	listener    net.Listener
	mu          sync.Mutex
	mode        string
	messages    [][]byte
	connections int
	hook        func()
	wg          sync.WaitGroup
	conns       map[net.Conn]bool
}

func New(tlsConfig *tls.Config) (*Server, error) {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		return nil, e
	}
	if tlsConfig != nil {
		l = tls.NewListener(l, tlsConfig)
	}
	s := &Server{listener: l, mode: "accept", conns: map[net.Conn]bool{}}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			s.mu.Lock()
			s.connections++
			s.conns[c] = true
			s.mu.Unlock()
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				defer c.Close()
				defer func() { s.mu.Lock(); delete(s.conns, c); s.mu.Unlock() }()
				s.serve(c)
			}()
		}
	}()
	return s, nil
}
func (s *Server) Port() string            { _, p, _ := net.SplitHostPort(s.listener.Addr().String()); return p }
func (s *Server) Mode(mode string)        { s.mu.Lock(); s.mode = mode; s.mu.Unlock() }
func (s *Server) BeforeFinal(hook func()) { s.mu.Lock(); s.hook = hook; s.mu.Unlock() }
func (s *Server) Messages() [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := [][]byte{}
	for _, m := range s.messages {
		out = append(out, append([]byte(nil), m...))
	}
	return out
}
func (s *Server) Connections() int { s.mu.Lock(); defer s.mu.Unlock(); return s.connections }
func (s *Server) Close() {
	s.listener.Close()
	s.mu.Lock()
	for c := range s.conns {
		c.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
}
func (s *Server) serve(c net.Conn) {
	r := textproto.NewReader(bufio.NewReader(c))
	io.WriteString(c, "220 fixture ESMTP\r\n")
	for {
		line, e := r.ReadLine()
		if e != nil {
			return
		}
		command := strings.ToUpper(strings.SplitN(line, " ", 2)[0])
		s.mu.Lock()
		mode := s.mode
		hook := s.hook
		s.mu.Unlock()
		switch command {
		case "EHLO":
			io.WriteString(c, "250-fixture\r\n250 8BITMIME\r\n")
		case "HELO", "MAIL", "RSET":
			io.WriteString(c, "250 OK\r\n")
		case "RCPT":
			if mode == "reject" {
				io.WriteString(c, "550 fixture recipient rejected\r\n")
			} else {
				io.WriteString(c, "250 OK\r\n")
			}
		case "DATA":
			io.WriteString(c, "354 Send body\r\n")
			body, e := r.ReadDotBytes()
			if e != nil {
				return
			}
			s.mu.Lock()
			s.messages = append(s.messages, body)
			s.mu.Unlock()
			if hook != nil {
				hook()
			}
			if mode == "drop" {
				return
			}
			if mode == "reject_after_body" {
				io.WriteString(c, "451 fixture not accepted\r\n")
			} else {
				io.WriteString(c, "250 2.0.0 fixture accepted\r\n")
			}
		case "QUIT":
			if mode != "quit_drop" {
				io.WriteString(c, "221 Bye\r\n")
			}
			return
		default:
			io.WriteString(c, "502 Unsupported fixture command\r\n")
		}
	}
}
