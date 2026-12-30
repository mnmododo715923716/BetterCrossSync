package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
)

const version = "1.1.0"

const usage = `BetterCrossSync for Linux • TLS relay client

  bettercrosssync login --server HOST[:PORT] --fingerprint SHA256 [--name NAME]
  bettercrosssync run [--clipboard auto|wayland|x11|off] [--download-dir DIR]
  bettercrosssync devices
  bettercrosssync send --to DEVICE_UUID FILE
  bettercrosssync status | profile | logout | version

Login reads the key privately from the terminal or one line of stdin.
Keep run open while using devices or send from another terminal.
Clipboard updates reach all other online devices. Use "run --clipboard off"
for files only. The default inbox is ~/Downloads/BetterCrossSync.`

func login(ctx context.Context, dir string, args []string) error {
	flags := flag.NewFlagSet("login", flag.ContinueOnError)
	server := flags.String("server", "", "relay host and optional port")
	pin := flags.String("fingerprint", "", "full SHA-256 from the relay console")
	hostname, _ := os.Hostname()
	name := flags.String("name", hostname, "device name")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *server == "" || *pin == "" {
		return errors.New("login requires --server and --fingerprint; enter the key at the prompt")
	}
	address, err := normalizeServer(*server)
	if err != nil {
		return err
	}
	fp, err := normalizePin(*pin)
	if err != nil {
		return err
	}
	if !validName(*name) {
		return errors.New("use a device name with 1 to 64 printable characters")
	}
	id := newDeviceID()
	if prev, err := readProfile(dir); err == nil && prev.Fingerprint == fp {
		id = prev.ID
	}
	raw, err := readSecret()
	if err != nil {
		return errors.New("could not read login key from stdin")
	}
	token, err := deriveToken(raw, fp, id)
	clear(raw)
	if err != nil {
		return err
	}
	c := credentials{profile: profile{Server: address, Fingerprint: fp, Name: *name, ID: id}, Token: token}
	conn, err := connect(ctx, c)
	if err != nil {
		return err
	}
	conn.send(13, 0, nil)
	conn.Close()
	if err = saveProfile(dir, c); err != nil {
		return err
	}
	fmt.Println("Signed in. Start sync with: bettercrosssync run")
	return nil
}

func syncClient(ctx context.Context, dir string, args []string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	flags := flag.NewFlagSet("run", flag.ContinueOnError)
	backend := flags.String("clipboard", "auto", "auto, x11, wayland or off")
	target := flags.String("download-dir", filepath.Join(home, "Downloads", "BetterCrossSync"), "destination for received files")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *target == "" {
		return errors.New("expected --clipboard or --download-dir")
	}
	cred, err := readProfile(dir)
	if err != nil {
		return err
	}
	inbox, err := filepath.Abs(*target)
	if err != nil {
		return err
	}
	root, err := fileDirectory(inbox, true)
	if err != nil {
		return fmt.Errorf("cannot open inbox: %w", err)
	}
	root.Close()
	listener, err := controlSocket(dir)
	if err != nil {
		return err
	}
	defer listener.Close()
	c := &client{status: status{DownloadDir: inbox, Message: "Starting", Devices: []device{}}}
	go c.control(listener)
	return c.run(ctx, cred, *backend)
}

func execute(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Println(usage)
		return nil
	}
	if args[0] == "--version" || args[0] == "version" {
		fmt.Println("BetterCrossSync", version)
		return nil
	}
	dir, err := configDir()
	if err != nil {
		return err
	}
	cmd := args[0]
	if cmd == "login" || cmd == "run" || cmd == "logout" {
		lock, err := lockProfile(dir)
		if err != nil {
			return err
		}
		defer lock.Close()
	}
	switch cmd {
	case "login":
		return login(ctx, dir, args[1:])
	case "run":
		return syncClient(ctx, dir, args[1:])
	case "send":
		flags := flag.NewFlagSet("send", flag.ContinueOnError)
		id := flags.String("to", "", "recipient UUID from devices")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 1 || !uuidPattern.MatchString(*id) {
			return errors.New("usage: bettercrosssync send --to DEVICE_UUID FILE")
		}
		path, err := filepath.Abs(flags.Arg(0))
		if err != nil {
			return err
		}
		if _, err = call(dir, request{Command: "send", ID: *id, Path: path}); err != nil {
			return err
		}
		fmt.Println("Sent to the relay. Confirm receipt on the destination device.")
	case "status", "devices":
		st, err := call(dir, request{Command: "status"})
		if err != nil {
			return err
		}
		if cmd == "status" {
			return json.NewEncoder(os.Stdout).Encode(st)
		}
		if !st.Connected {
			return errors.New("relay is not connected")
		}
		if len(st.Devices) == 0 {
			fmt.Println("No other devices online.")
		}
		for _, dev := range st.Devices {
			fmt.Printf("%s  %s\n", dev.ID, dev.Name)
		}
	case "profile":
		cred, err := readProfile(dir)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(cred.profile)
	case "logout":
		if len(args) != 1 {
			return errors.New("usage: bettercrosssync logout")
		}
		err := os.Remove(filepath.Join(dir, "profile.json"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		fmt.Println("Local login forgotten.")
	default:
		return errors.New(strings.Split(usage, "\n")[0] + ": unknown command; see --help")
	}
	return nil
}

func main() {
	log.SetFlags(log.Ltime)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := execute(ctx, os.Args[1:])
	stop()
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "bettercrosssync:", err)
		os.Exit(1)
	}
}
