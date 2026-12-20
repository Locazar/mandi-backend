package otp

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newHash(t *testing.T, s *MobileOTPService, code string) string {
	t.Helper()
	h, err := s.HashOTP(code)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestVerifyOTP_CorrectCodeWorks(t *testing.T) {
	s := NewMobileOTPService(time.Minute)
	h := newHash(t, s, "123456")
	if err := s.VerifyOTP("123456", h); err != nil {
		t.Fatalf("correct code refused: %v", err)
	}
}

// A real person who mistypes a few times still gets in.
func TestVerifyOTP_CorrectAfterFewMistakes(t *testing.T) {
	s := NewMobileOTPService(time.Minute)
	h := newHash(t, s, "123456")
	for i := 0; i < MaxOTPAttempts-1; i++ {
		if err := s.VerifyOTP("000000", h); err == nil || errors.Is(err, ErrTooManyAttempts) {
			t.Fatalf("try %d: want a plain wrong-code error, got %v", i+1, err)
		}
	}
	if err := s.VerifyOTP("123456", h); err != nil {
		t.Fatalf("correct code on the last allowed try refused: %v", err)
	}
}

func TestVerifyOTP_LockedAfterMaxWrongTries(t *testing.T) {
	s := NewMobileOTPService(time.Minute)
	h := newHash(t, s, "123456")
	for i := 0; i < MaxOTPAttempts; i++ {
		_ = s.VerifyOTP("000000", h)
	}
	if err := s.VerifyOTP("123456", h); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("after %d wrong tries the correct code must be refused, got %v", MaxOTPAttempts, err)
	}
}

// A new OTP (new hash) is not affected by the old one being locked.
func TestVerifyOTP_NewCodeUnaffected(t *testing.T) {
	s := NewMobileOTPService(time.Minute)
	old := newHash(t, s, "111111")
	for i := 0; i < MaxOTPAttempts; i++ {
		_ = s.VerifyOTP("000000", old)
	}
	fresh := newHash(t, s, "222222")
	if err := s.VerifyOTP("222222", fresh); err != nil {
		t.Fatalf("a newly requested code was refused: %v", err)
	}
}

// Many guesses sent at the same moment still get at most MaxOTPAttempts tries.
func TestVerifyOTP_ParallelGuessesCapped(t *testing.T) {
	s := NewMobileOTPService(time.Minute)
	h := newHash(t, s, "123456")
	var wrong int64
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.VerifyOTP("000000", h); err != nil && !errors.Is(err, ErrTooManyAttempts) {
				atomic.AddInt64(&wrong, 1)
			}
		}()
	}
	wg.Wait()
	if wrong != MaxOTPAttempts {
		t.Fatalf("parallel guesses compared %d times, want exactly %d", wrong, MaxOTPAttempts)
	}
}
