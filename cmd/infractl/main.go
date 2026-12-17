package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
)

func serverURL() string {
	if s := os.Getenv("INFRACTL_SERVER"); s != "" {
		return s
	}
	return "http://localhost:8080"
}

func call(method, path string, body any) {
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, serverURL()+path, reader)
	if err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fmt.Println("error: cannot reach the InfraCTL server:", err)
		os.Exit(1)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	fmt.Println(string(out))
	if resp.StatusCode >= 400 {
		os.Exit(1)
	}
}

func usage() {
	fmt.Println(`InfraCTL - self-service infrastructure CLI

Usage:
  infractl create-service --name <name> --env <env> --owner <owner>
  infractl deploy --name <name> --image <image>
  infractl list
  infractl delete --name <name>

Set INFRACTL_SERVER to change the API address (default http://localhost:8080)`)
	os.Exit(1)
}

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "create-service":
		fs := flag.NewFlagSet("create-service", flag.ExitOnError)
		name := fs.String("name", "", "service name")
		env := fs.String("env", "dev", "environment")
		owner := fs.String("owner", "unknown", "owner")
		fs.Parse(os.Args[2:])
		if *name == "" {
			fmt.Println("--name is required")
			os.Exit(1)
		}
		call("POST", "/services", map[string]string{"name": *name, "env": *env, "owner": *owner})
	case "deploy":
		fs := flag.NewFlagSet("deploy", flag.ExitOnError)
		name := fs.String("name", "", "service name")
		image := fs.String("image", "", "container image")
		fs.Parse(os.Args[2:])
		if *name == "" || *image == "" {
			fmt.Println("--name and --image are required")
			os.Exit(1)
		}
		call("POST", "/services/"+*name+"/deploy", map[string]string{"image": *image})
	case "list":
		call("GET", "/services", nil)
	case "delete":
		fs := flag.NewFlagSet("delete", flag.ExitOnError)
		name := fs.String("name", "", "service name")
		fs.Parse(os.Args[2:])
		if *name == "" {
			fmt.Println("--name is required")
			os.Exit(1)
		}
		call("DELETE", "/services/"+*name, nil)
	default:
		usage()
	}
}