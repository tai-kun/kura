//go:build darwin

package platform

func detectUserDirs(_ string) map[string]string {
	return nil
}
