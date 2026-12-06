//declscope:namespace update

package usecase

import (
	"fmt"
	"math/rand/v2"
	"testing"
)

func genCleanReleaseVersion(rng *rand.Rand) string {
	return fmt.Sprintf("v%d.%d.%d", rng.IntN(5), rng.IntN(10), rng.IntN(10))
}

func TestProperty_SemVerAndGitDescribeDowngradePrevention(t *testing.T) {
	// Arrange
	rng := rand.New(rand.NewPCG(28, 2026))
	newerCount, notNewerCount, transitivityChecked := 0, 0, 0

	// Act
	for range 500 {
		a := genCleanReleaseVersion(rng)
		b := genCleanReleaseVersion(rng)
		c := genCleanReleaseVersion(rng)

		if isNewerVersion(a, a) {
			t.Fatalf("irreflexivity violated for %s", a)
		}
		ab := isNewerVersion(a, b)
		ba := isNewerVersion(b, a)
		if ab && ba {
			t.Fatalf("asymmetry violated for %s vs %s", a, b)
		}
		if ab {
			newerCount++
		} else {
			notNewerCount++
		}
		if ab && isNewerVersion(b, c) {
			transitivityChecked++
			if !isNewerVersion(a, c) {
				t.Fatalf("transitivity violated: %s > %s > %s", a, b, c)
			}
		}

		ahead := fmt.Sprintf("%s-%d-g1234567", a, rng.IntN(10)+1)
		if isNewerVersion(ahead, "v0.0.1") {
			t.Fatalf("accepted git-describe ahead version %q as upgrade", ahead)
		}
		if isNewerVersion(a+"-dirty", "v0.0.1") {
			t.Fatalf("accepted dirty version %q as upgrade", a+"-dirty")
		}
		pre := fmt.Sprintf("v%d.%d.%d-rc.1", rng.IntN(5)+6, rng.IntN(5), rng.IntN(5))
		if isNewerVersion(pre, a) {
			t.Fatalf("stable %q auto-upgraded to prerelease %q", a, pre)
		}
	}

	// Assert
	if newerCount == 0 || notNewerCount == 0 || transitivityChecked == 0 {
		t.Fatalf("vacuous SemVer PBT: newer=%d notNewer=%d transitivity=%d", newerCount, notNewerCount, transitivityChecked)
	}
}

func TestProperty_ValidateArchiveEntryPath_RejectsAllSlipPaths(t *testing.T) {
	// Arrange
	rng := rand.New(rand.NewPCG(28, 999))
	validCount, rejectedCount := 0, 0

	// Act
	for i := range 500 {
		var entry string
		var shouldReject bool
		switch rng.IntN(7) {
		case 0:
			entry = fmt.Sprintf("../evil-%d", i)
			shouldReject = true
		case 1:
			entry = fmt.Sprintf("a/b/../../../etc/passwd-%d", i)
			shouldReject = true
		case 2:
			entry = fmt.Sprintf("/abs/path/bin-%d", i)
			shouldReject = true
		case 3:
			entry = fmt.Sprintf(`a\..\..\evil-%d`, i)
			shouldReject = true
		case 4:
			entry = fmt.Sprintf("kura\x00-%d", i)
			shouldReject = true
		default:
			entry = fmt.Sprintf("release/v1/kura-%d", i)
			shouldReject = false
		}
		err := validateArchiveEntryPath(entry)
		if shouldReject {
			if err == nil {
				t.Fatalf("expected Zip/Tar Slip path %q to be rejected", entry)
			}
			rejectedCount++
		} else {
			if err != nil {
				t.Fatalf("expected safe archive path %q to be accepted, got %v", entry, err)
			}
			validCount++
		}
	}

	// Assert
	if validCount == 0 || rejectedCount == 0 {
		t.Fatalf("vacuous archive path PBT: valid=%d rejected=%d", validCount, rejectedCount)
	}
}
