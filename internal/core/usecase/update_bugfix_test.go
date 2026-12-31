//declscope:namespace update

package usecase

import (
	"testing"

	"github.com/tai-kun/kura/internal/core/domain"
)

func TestSelectAllowedPackageExt_AmbiguousPreferredExtFailsClosed(t *testing.T) {
	// Arrange
	assets := []domain.ReleaseAsset{
		{Name: "kura_v1.0.0_linux_amd64.tar.gz"},
		{Name: "kura_v1.0.0-extra_linux_amd64.tar.gz"},
		{Name: "kura_v1.0.0_linux_amd64.AppImage"},
	}

	// Act
	got := selectAllowedPackageExt(assets, "linux", "amd64")

	// Assert
	if got != "" {
		t.Fatalf("expected empty extension when preferred extension .tar.gz matches multiple assets, got %q", got)
	}
}
