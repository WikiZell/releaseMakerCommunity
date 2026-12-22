// Command rmc-release-sign makes and uses the key that signs companion releases.
//
//	rmc-release-sign gen <private-key-file>   new key pair: private key to the file (base64
//	                                          seed), public key printed for update.PublicKey
//	rmc-release-sign sign <file>              writes <file>.sig; the private key is read from
//	                                          the RMC_UPDATE_SIGNING_KEY environment variable
//	rmc-release-sign verify <file> <pubkey>   checks <file>.sig
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "rmc-release-sign:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) < 2 {
		return errors.New("usage: rmc-release-sign gen <key-file> | sign <file> | verify <file> <public-key>")
	}
	switch args[0] {
	case "gen":
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		if _, err := os.Stat(args[1]); err == nil {
			return fmt.Errorf("%s exists: refusing to overwrite a signing key", args[1])
		}
		seed := base64.StdEncoding.EncodeToString(priv.Seed())
		if err := os.WriteFile(args[1], []byte(seed+"\n"), 0o600); err != nil {
			return err
		}
		fmt.Println(base64.StdEncoding.EncodeToString(pub))
		return nil
	case "sign":
		seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv("RMC_UPDATE_SIGNING_KEY")))
		if err != nil || len(seed) != ed25519.SeedSize {
			return errors.New("RMC_UPDATE_SIGNING_KEY must hold the base64 key made by gen")
		}
		data, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		sig := ed25519.Sign(ed25519.NewKeyFromSeed(seed), data)
		return os.WriteFile(args[1]+".sig", []byte(base64.StdEncoding.EncodeToString(sig)+"\n"), 0o644)
	case "verify":
		if len(args) != 3 {
			return errors.New("usage: rmc-release-sign verify <file> <public-key>")
		}
		pub, err := base64.StdEncoding.DecodeString(args[2])
		if err != nil || len(pub) != ed25519.PublicKeySize {
			return errors.New("not an Ed25519 public key")
		}
		data, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		raw, err := os.ReadFile(args[1] + ".sig")
		if err != nil {
			return err
		}
		sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
		if err != nil || !ed25519.Verify(pub, data, sig) {
			return errors.New("bad signature")
		}
		fmt.Println("signature ok")
		return nil
	}
	return fmt.Errorf("unknown command %q", args[0])
}
