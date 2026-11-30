//go:build cgo

package embeddeddolt_test

import (
	"reflect"
	"testing"
)

func TestReadyUpdateAcknowledged(t *testing.T) {
	te := newTestEnv(t, "ru")
	role, err := te.store.BatchApplier()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.ValueOf(role).MethodByName("ApplyReadyUpdate").IsValid() {
		t.Fatal("actual BatchApplier does not acknowledge atomic ready-update")
	}
}
