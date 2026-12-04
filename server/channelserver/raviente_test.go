package channelserver

import (
	"math"
	"testing"
)

func raviSemaphoreWithClients(name string, count int) *Semaphore {
	sema := &Semaphore{
		name:    name,
		clients: make(map[*Session]uint32, count),
	}
	for i := 0; i < count; i++ {
		sema.clients[&Session{}] = uint32(i + 1)
	}
	return sema
}

func TestGetRaviSemaphore_MatchesAnySuffix(t *testing.T) {
	// Live ZZ clients create "hs_l0u111111k5" (general register bank); the
	// suffix must not be hardcoded to the old "...3" state semaphore.
	tests := []string{
		"hs_l0u111111k5",
		"hs_l0u111111k3",
		"hs_l0u111111k4",
		"hs_l0u3",
	}

	for _, name := range tests {
		t.Run(name, func(t *testing.T) {
			s := createMockServerWithRaviente()
			want := raviSemaphoreWithClients(name, 1)
			s.semaphore[name] = want

			if got := s.getRaviSemaphore(); got != want {
				t.Errorf("getRaviSemaphore() = %v, want %s", got, name)
			}
		})
	}
}

func TestGetRaviSemaphore_IgnoresNonRaviente(t *testing.T) {
	s := createMockServerWithRaviente()
	s.semaphore["ta_l0s14k63"] = raviSemaphoreWithClients("ta_l0s14k63", 3)
	s.semaphore["gl_l0uF11111k3"] = raviSemaphoreWithClients("gl_l0uF11111k3", 3)

	if got := s.getRaviSemaphore(); got != nil {
		t.Errorf("getRaviSemaphore() = %v, want nil", got)
	}
}

func TestGetRaviSemaphore_PrefersMostClients(t *testing.T) {
	s := createMockServerWithRaviente()
	s.semaphore["state"] = raviSemaphoreWithClients("hs_l0u111111k3", 1)
	s.semaphore["support"] = raviSemaphoreWithClients("hs_l0u111111k4", 2)
	want := raviSemaphoreWithClients("hs_l0u111111k5", 5)
	s.semaphore["general"] = want

	if got := s.getRaviSemaphore(); got != want {
		t.Errorf("getRaviSemaphore() = %v, want the semaphore with the most clients", got)
	}
}

func TestGetRaviMultiplier_NoSemaphore(t *testing.T) {
	s := createMockServerWithRaviente()
	if got := s.GetRaviMultiplier(); got != 0 {
		t.Errorf("GetRaviMultiplier() = %v, want 0", got)
	}
}

func TestGetRaviMultiplier_NoClients(t *testing.T) {
	s := createMockServerWithRaviente()
	s.semaphore["hs_l0u111111k5"] = raviSemaphoreWithClients("hs_l0u111111k5", 0)

	// Must not divide by zero.
	if got := s.GetRaviMultiplier(); got != 0 {
		t.Errorf("GetRaviMultiplier() = %v, want 0", got)
	}
}

func TestGetRaviMultiplier_Fractional(t *testing.T) {
	s := createMockServerWithRaviente()
	s.semaphore["hs_l0u111111k5"] = raviSemaphoreWithClients("hs_l0u111111k5", 3)
	s.raviente.register[9] = 0 // small raid: 4 players expected

	want := 4.0 / 3.0
	if got := s.GetRaviMultiplier(); math.Abs(got-want) > 1e-9 {
		t.Errorf("GetRaviMultiplier() = %v, want %v", got, want)
	}
}

func TestGetRaviMultiplier_EnoughPlayers(t *testing.T) {
	s := createMockServerWithRaviente()
	s.semaphore["hs_l0u111111k5"] = raviSemaphoreWithClients("hs_l0u111111k5", 24)
	s.raviente.register[9] = 10 // large raid: 24 players expected

	if got := s.GetRaviMultiplier(); got != 1 {
		t.Errorf("GetRaviMultiplier() = %v, want 1", got)
	}
}
