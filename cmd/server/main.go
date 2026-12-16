package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os/exec"
	"regexp"
	"strings"
	"sync"
)

type Service struct {
	Name      string `json:"name"`
	Owner     string `json:"owner"`
	Env       string `json:"env"`
	Namespace string `json:"namespace"`
}

var (
	mu       sync.Mutex
	services = map[string]Service{}
	nameRe   = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
)

// runKubectl runs a kubectl command and returns its output.
func runKubectl(stdin []byte, args ...string) ([]byte, error) {
	cmd := exec.Command("kubectl", args...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("kubectl %v failed: %s", args, stderr.String())
	}
	return stdout.Bytes(), nil
}

// applyYAML generates YAML with a dry run, then applies it.
// "apply" is idempotent: running it twice causes no error or duplicate.
func applyDryRun(args ...string) error {
	yaml, err := runKubectl(nil, append(args, "--dry-run=client", "-o", "yaml")...)
	if err != nil {
		return err
	}
	_, err = runKubectl(yaml, "apply", "-f", "-")
	return err
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func createService(w http.ResponseWriter, r *http.Request) {
	var req Service
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, 400, "invalid JSON")
		return
	}
	if !nameRe.MatchString(req.Name) || !nameRe.MatchString(req.Env) {
		writeError(w, 400, "name and env must use lowercase letters, numbers, or hyphens")
		return
	}
	req.Namespace = req.Name + "-" + req.Env
	if len(req.Namespace) > 63 {
		writeError(w, 400, "name plus env is too long")
		return
	}
	if err := applyDryRun("create", "namespace", req.Namespace); err != nil {
		writeError(w, 500, err.Error())
		return
	}
	mu.Lock()
	services[req.Name] = req
	mu.Unlock()
	writeJSON(w, 201, req)
}

func listServices(w http.ResponseWriter, r *http.Request) {
	mu.Lock()
	defer mu.Unlock()
	list := make([]Service, 0, len(services))
	for _, s := range services {
		list = append(list, s)
	}
	writeJSON(w, 200, list)
}

func deployService(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var body struct {
		Image string `json:"image"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Image == "" || strings.HasPrefix(body.Image, "-") {
		writeError(w, 400, "a valid image is required")
		return
	}
	mu.Lock()
	svc, ok := services[name]
	mu.Unlock()
	if !ok {
		writeError(w, 404, "service not found")
		return
	}
	if err := applyDryRun("create", "deployment", name, "--image", body.Image, "-n", svc.Namespace); err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]string{"status": "deployed", "namespace": svc.Namespace, "image": body.Image})
}

func deleteService(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	mu.Lock()
	svc, ok := services[name]
	mu.Unlock()
	if !ok {
		writeError(w, 404, "service not found")
		return
	}
	if _, err := runKubectl(nil, "delete", "namespace", svc.Namespace, "--ignore-not-found"); err != nil {
		writeError(w, 500, err.Error())
		return
	}
	mu.Lock()
	delete(services, name)
	mu.Unlock()
	writeJSON(w, 200, map[string]string{"status": "deleted", "name": name})
}

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /services", createService)
	mux.HandleFunc("GET /services", listServices)
	mux.HandleFunc("POST /services/{name}/deploy", deployService)
	mux.HandleFunc("DELETE /services/{name}", deleteService)

	log.Println("InfraCTL API listening on :8080")
	log.Fatal(http.ListenAndServe(":8080", mux))
}