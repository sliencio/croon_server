package httpapi

import (
	"path/filepath"
	"testing"
)

func TestSplitRootPaths(t *testing.T) {
	got := splitRootPaths("  /data/books : /data/music :: /data/books \n")

	want := []string{
		filepath.Clean("/data/books"),
		filepath.Clean("/data/music"),
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got[%d] = %q, want %q", i, got[i], want[i])
		}
	}

	if splitRootPaths("   ") != nil {
		t.Fatal("blank input should yield nil")
	}
}

func TestFnOSRootsFromEnv(t *testing.T) {
	t.Setenv("TRIM_DATA_ACCESSIBLE_PATHS", "/data/books:/data/music")
	t.Setenv("TRIM_DATA_SHARE_PATHS", "/data/books:/srv/media")

	roots := fnosRoots()
	if len(roots) != 3 {
		t.Fatalf("got %d roots: %+v", len(roots), roots)
	}
	// 两个变量的结果合并，重复的 /data/books 只保留一次。
	if roots[0].Path != filepath.Clean("/data/books") || roots[0].Source != "fnos" {
		t.Fatalf("roots[0] = %+v", roots[0])
	}
	if roots[2].Path != filepath.Clean("/srv/media") || roots[2].Source != "fnos-share" {
		t.Fatalf("roots[2] = %+v", roots[2])
	}
}

func TestWithinAuthorizedRoots(t *testing.T) {
	root := filepath.Clean("/data/books")
	roots := []rootEntry{{Path: root}}

	child := filepath.Join(root, "三体", "第一卷")
	if !withinAuthorizedRoots(child, roots) {
		t.Fatalf("%q should be inside %q", child, root)
	}
	if !withinAuthorizedRoots(root, roots) {
		t.Fatal("root itself should be allowed")
	}

	// 前缀相同的兄弟目录不算在里面。
	sibling := root + "2"
	if withinAuthorizedRoots(sibling, roots) {
		t.Fatalf("%q must not be treated as inside %q", sibling, root)
	}

	// 没有授权列表时不限制（非飞牛环境）。
	if !withinAuthorizedRoots(filepath.Clean("/anywhere"), nil) {
		t.Fatal("nil roots should not restrict")
	}
}
