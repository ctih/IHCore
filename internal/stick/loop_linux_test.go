package stick

import (
	"os"
	"testing"
)

// TestGrowDisk grows a real file system: IHC_DISK is where the data partition of a
// (simulated) stick is mounted. Needs root; system/test-grow.sh runs it.
func TestGrowDisk(t *testing.T) {
	dir := os.Getenv("IHC_DISK")
	if dir == "" {
		t.Skip("IHC_DISK is not set")
	}
	before := Read(dir)
	t.Logf("before %+v", before)
	if !before.CanGrow {
		t.Fatal("cannot grow")
	}
	after, err := Grow(dir)
	t.Logf("after %+v", after)
	if err != nil || after.CanGrow || after.Size <= before.Size || after.Disk-after.Size > 300<<20 {
		t.Fatalf("%v", err)
	}
	if again, err := Grow(dir); err != nil || again != after || Read(dir) != after {
		t.Errorf("a second time: %+v, %v", again, err)
	}
}
