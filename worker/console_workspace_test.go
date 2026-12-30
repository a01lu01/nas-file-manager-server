package main

import "testing"

func TestConsoleSingleSlotConcurrentAccounting(t *testing.T) {
	w := profileWork(t)
	done := make(chan error, 1)
	go func() {
		for range 32 {
			if err := writeState(w.root, historyFile, []activity{}); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	for {
		if _, err := w.used(); err != nil {
			<-done
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			return
		default:
		}
	}
}
