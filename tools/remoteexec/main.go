package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"golang.org/x/crypto/ssh"
)

func main() {
	host := flag.String("host", os.Getenv("SSH_HOST"), "ssh host:port")
	user := flag.String("user", os.Getenv("SSH_USER"), "ssh user")
	password := flag.String("password", os.Getenv("SSH_PASSWORD"), "ssh password")
	flag.Parse()
	if *host == "" || *user == "" || *password == "" {
		fmt.Fprintln(os.Stderr, "SSH_HOST, SSH_USER, SSH_PASSWORD are required")
		os.Exit(2)
	}
	if !strings.Contains(*host, ":") {
		*host += ":22"
	}
	client, err := ssh.Dial("tcp", *host, &ssh.ClientConfig{
		User: *user,
		Auth: []ssh.AuthMethod{ssh.Password(*password)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "dial:", err)
		os.Exit(1)
	}
	defer client.Close()
	session, err := client.NewSession()
	if err != nil {
		fmt.Fprintln(os.Stderr, "session:", err)
		os.Exit(1)
	}
	defer session.Close()
	command := strings.Join(flag.Args(), " ")
	if command == "" {
		command = "echo OK; id; hostname"
	}
	session.Stdout = os.Stdout
	session.Stderr = os.Stderr
	if err := session.Run(command); err != nil {
		fmt.Fprintln(os.Stderr, "run:", err)
		os.Exit(1)
	}
}
