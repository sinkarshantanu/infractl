package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Service struct {
	Name      string `json:"name"`
	Owner     string `json:"owner"`
	Env       string `json:"env"`
	Namespace string `json:"namespace"`
}

var (
	db     *pgxpool.Pool
	nameRe = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
)

func initDB(ctx context.Context) {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		url = "postgres://postgres:infra@localhost:5432/infractl"
	}
	var err error
	db, err = pgxpool.New(ctx, url)
	if err != nil {
		log.Fatal(err)
	}
	if err = db.Ping(ctx); err != nil {
		log.Fatal("cannot reach database: ", err)
	}
	_, err = db.Exec(ctx, `CREATE TABLE IF NOT EXISTS services (
		name TEXT PRIMARY KEY,
		owner TEXT NOT NULL,
		env TEXT NOT NULL,
		namespace TEXT NOT NULL,
		created_at TIMESTAMPTZ NOT NULL DEFAULT now()
	)`)
	if err != nil {
		log.Fatal("cannot create table: ", err)
	}
}

func getService(ctx context.Context, name string) (Service, bool, error) {
	var s Service
	err := db.QueryRow(ctx, "SELECT name, owner, env, namespace FROM services WHERE name=$1", name).
		Scan(&s.Name, &s.Owner, &s.Env, &s.Namespace)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, false, nil
	}
	return s, err == nil, err
}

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

// applyDryRun generates YAML with a dry run, then applies it.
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
	_, err := db.Exec(r.Context(), `INSERT INTO services (name, owner, env, namespace)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (name) DO UPDATE SET owner=EXCLUDED.owner, env=EXCLUDED.env, namespace=EXCLUDED.namespace`,
		req.Name, req.Owner, req.Env, req.Namespace)
	if err != nil {
		writeError(w, 500, "database error: "+err.Error())
		return
	}
	writeJSON(w, 201, req)
}

func listServices(w http.ResponseWriter, r *http.Request) {
	rows, err := db.Query(r.Context(), "SELECT name, owner, env, namespace FROM services ORDER BY name")
	if err != nil {
		writeError(w, 500, "database error: "+err.Error())
		return
	}
	defer rows.Close()
	list := []Service{}
	for rows.Next() {
		var s Service
		if err := rows.Scan(&s.Name, &s.Owner, &s.Env, &s.Namespace); err != nil {
			writeError(w, 500, err.Error())
			return
		}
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
	svc, ok, err := getService(r.Context(), name)
	if err != nil {
		writeError(w, 500, "database error: "+err.Error())
		return
	}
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
	svc, ok, err := getService(r.Context(), name)
	if err != nil {
		writeError(w, 500, "database error: "+err.Error())
		return
	}
	if !ok {
		writeError(w, 404, "service not found")
		return
	}
	if _, err := runKubectl(nil, "delete", "namespace", svc.Namespace, "--ignore-not-found"); err != nil {
		writeError(w, 500, err.Error())
		return
	}
	if _, err := db.Exec(r.Context(), "DELETE FROM services WHERE name=$1", name); err != nil {
		writeError(w, 500, "database error: "+err.Error())
		return
	}
	writeJSON(w, 200, map[string]string{"status": "deleted", "name": name})
}

func main() {
	defer initTracing()()
	initDB(context.Background())
	defer db.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("POST /services", createService)
	mux.HandleFunc("GET /services", listServices)
	mux.HandleFunc("POST /services/{name}/deploy", deployService)
	mux.HandleFunc("DELETE /services/{name}", deleteService)

	log.Println("InfraCTL API listening on :8080")
	registerMetrics(mux)
	log.Fatal(http.ListenAndServe(":8080", withTracing(instrument(mux))))
}