package esphome

import "net"

// DisconnectClients closes every open connection, including ones still in their
// handshake, and returns how many it closed. The server keeps listening, so a client
// that comes back at once is served; after the key was replaced it meets the new key.
func (s *Server) DisconnectClients() int {
	s.mu.Lock()
	conns := make([]net.Conn, 0, len(s.conns))
	for c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	for _, c := range conns {
		c.Close()
	}
	return len(conns)
}

// Connections is the number of open connections, handshakes in progress included.
func (s *Server) Connections() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.conns)
}

// Listening reports whether the server has opened its port.
func (s *Server) Listening() bool {
	select {
	case <-s.ready:
		return true
	default:
		return false
	}
}
