package queue

import "testing"

func TestChangesIsClosedByThePublishAfterIt(t *testing.T) {
	s := &Service{}
	before := s.Changes()
	select {
	case <-before:
		t.Fatal("closed before any publish")
	default:
	}
	s.publish(false)
	<-before
	select {
	case <-s.Changes():
		t.Fatal("the replacement channel starts open")
	default:
	}
}
