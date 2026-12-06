package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tai-kun/kura/internal/adapter/updater"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}

	var err error
	switch os.Args[1] {
	case "keygen":
		err = runKeygen(os.Args[2:])
	case "sign":
		err = runSign(os.Args[2:])
	case "verify":
		err = runVerify(os.Args[2:])
	default:
		printUsage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, "usage: kura-sign <keygen|sign|verify> [flags]")
}

func runKeygen(args []string) error {
	fs := flag.NewFlagSet("keygen", flag.ContinueOnError)
	pubOut := fs.String("pub-out", "", "optional path to write public key")
	keyOut := fs.String("key-out", "", "optional path to write private key seed (mode 0600)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	pub, seed, err := updater.GenerateReleaseKeyPair()
	if err != nil {
		return err
	}

	if *pubOut != "" {
		cleanPub := filepath.Clean(*pubOut)
		if err := os.WriteFile(cleanPub, []byte(pub+"\n"), 0o644); err != nil { //nolint:gosec // user-specified output path for non-secret public key
			return fmt.Errorf("write public key: %w", err)
		}
	}
	if *keyOut != "" {
		cleanKey := filepath.Clean(*keyOut)
		if err := os.WriteFile(cleanKey, []byte(seed+"\n"), 0o600); err != nil { //nolint:gosec // user-specified output path for private key with 0600 permissions
			return fmt.Errorf("write private key seed: %w", err)
		}
	}
	if *pubOut == "" && *keyOut == "" {
		fmt.Printf("KURA_RELEASE_PUBLIC_KEY=%s\n", pub)
		fmt.Printf("KURA_RELEASE_SIGNING_KEY=%s\n", seed)
	}
	return nil
}

func runSign(args []string) error {
	fs := flag.NewFlagSet("sign", flag.ContinueOnError)
	inPath := fs.String("in", "", "path to file to sign (e.g. SHA256SUMS)")
	outPath := fs.String("out", "", "path to write signature file")
	ctxStr := fs.String("context", "", "FIPS 204 signing context (e.g. kura-release:v0.2.1:tai-kun/kura)")
	keyFile := fs.String("key-file", "", "optional path to private key seed file (defaults to KURA_RELEASE_SIGNING_KEY env)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *inPath == "" || *outPath == "" || *ctxStr == "" {
		return fmt.Errorf("-in, -out, and -context are required")
	}

	seed, err := loadPrivateKeySeed(*keyFile)
	if err != nil {
		return err
	}

	data, err := os.ReadFile(filepath.Clean(*inPath)) //nolint:gosec // user-specified release checksum file
	if err != nil {
		return fmt.Errorf("read input file: %w", err)
	}
	sig, err := updater.SignReleaseChecksums(seed, data, *ctxStr)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Clean(*outPath), sig, 0o644); err != nil { //nolint:gosec // user-specified signature output file
		return fmt.Errorf("write signature file: %w", err)
	}
	return nil
}

func runVerify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	inPath := fs.String("in", "", "path to signed file (e.g. SHA256SUMS)")
	sigPath := fs.String("sig", "", "path to signature file")
	pubKey := fs.String("pub", "", "public key string (defaults to KURA_RELEASE_PUBLIC_KEY env)")
	version := fs.String("version", "", "expected release version tag (e.g. v0.2.1)")
	repo := fs.String("repo", "", "expected owner/repo (e.g. tai-kun/kura)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *inPath == "" || *sigPath == "" || strings.TrimSpace(*version) == "" || strings.TrimSpace(*repo) == "" {
		return fmt.Errorf("-in, -sig, -version, and -repo are required")
	}

	pub := strings.TrimSpace(*pubKey)
	if pub == "" {
		pub = strings.TrimSpace(os.Getenv("KURA_RELEASE_PUBLIC_KEY"))
	}
	if pub == "" {
		return fmt.Errorf("public key must be provided via -pub or KURA_RELEASE_PUBLIC_KEY")
	}

	data, err := os.ReadFile(filepath.Clean(*inPath)) //nolint:gosec // user-specified release checksum file
	if err != nil {
		return fmt.Errorf("read input file: %w", err)
	}
	sigBytes, err := os.ReadFile(filepath.Clean(*sigPath)) //nolint:gosec // user-specified signature file
	if err != nil {
		return fmt.Errorf("read signature file: %w", err)
	}
	return updater.VerifyReleaseSignature(pub, data, sigBytes, *version, *repo)
}

func loadPrivateKeySeed(keyFile string) (string, error) {
	if keyFile != "" {
		b, err := os.ReadFile(filepath.Clean(keyFile)) //nolint:gosec // user-specified private key file path
		if err != nil {
			return "", fmt.Errorf("read key file: %w", err)
		}
		defer clear(b)
		seed := strings.TrimSpace(string(b))
		if seed == "" {
			return "", fmt.Errorf("key file is empty")
		}
		return seed, nil
	}
	seed := strings.TrimSpace(os.Getenv("KURA_RELEASE_SIGNING_KEY"))
	if seed == "" {
		return "", fmt.Errorf("KURA_RELEASE_SIGNING_KEY environment variable or -key-file must be provided")
	}
	return seed, nil
}
