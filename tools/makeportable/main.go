package main

import (
	"encoding/base64"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/shanshuiapi/shanshui-zifang/internal/profile"
)

func main() {
	dataDir := flag.String("data", "", "data directory")
	password := flag.String("password", "", "portable password")
	host := flag.String("host", "127.0.0.1", "SSH host")
	port := flag.Int("port", 22, "SSH port")
	user := flag.String("user", "test", "SSH user")
	sshPassword := flag.String("ssh-password", "secret", "SSH password")
	localPort := flag.Int("local-port", 0, "local forward port")
	remotePort := flag.Int("remote-port", 22, "remote forward port")
	knownHostKey := flag.String("known-host-key", "", "base64 SSH host public key")
	autoConnect := flag.Bool("auto-connect", false, "mark tunnel for auto-connect")
	flag.Parse()
	if *dataDir == "" || *password == "" {
		fmt.Fprintln(os.Stderr, "-data and -password are required")
		os.Exit(2)
	}
	path := filepath.Join(*dataDir, "profiles.dpapi")
	store, err := profile.Open(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open:", err)
		os.Exit(1)
	}
	p := profile.Profile{ID: "portable-sample", Name: "可移植测试隧道", Host: *host, Port: *port, User: *user, AuthType: "password", Password: *sshPassword, AutoConnectOnNextStart: *autoConnect}
	if *localPort > 0 {
		p.Forwards = []profile.Forward{{LocalPort: *localPort, RemoteHost: "127.0.0.1", RemotePort: *remotePort}}
	}
	if *knownHostKey != "" {
		rawKey, err := base64.StdEncoding.DecodeString(*knownHostKey)
		if err != nil {
			fmt.Fprintln(os.Stderr, "decode known host key:", err)
			os.Exit(1)
		}
		if err := store.SetKnownHost(fmt.Sprintf("%s:%d", *host, *port), rawKey); err != nil {
			fmt.Fprintln(os.Stderr, "known host:", err)
			os.Exit(1)
		}
	}
	if err := store.Put(p); err != nil {
		fmt.Fprintln(os.Stderr, "put:", err)
		os.Exit(1)
	}
	if err := store.PutSettings(profile.Settings{AutoConnectOnLaunch: true, Configured: true}); err != nil {
		fmt.Fprintln(os.Stderr, "settings:", err)
		os.Exit(1)
	}
	recovery, err := store.EnablePortable(*password)
	if err != nil {
		fmt.Fprintln(os.Stderr, "enable:", err)
		os.Exit(1)
	}
	fmt.Println(recovery)
}
