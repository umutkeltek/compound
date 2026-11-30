package tooldoor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"
)

const (
	CatalogSchema      = "compound.tool-door.catalog.v1"
	catalogFile        = "catalog.json"
	CatalogStaleAfter  = 7 * 24 * time.Hour
	catalogListTimeout = 3 * time.Minute
	serverListTimeout  = 45 * time.Second
	schemaListParallel = 6
)

var namePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

var ErrCatalogMissing = errors.New("tool catalog missing: run `compound tools refresh`")

type Catalog struct {
	Schema         string   `json:"schema"`
	ObservedAt     string   `json:"observed_at"`
	SourceRevision string   `json:"source_revision"`
	Servers        []Server `json:"servers"`
}

type Server struct {
	Name   string `json:"name"`
	Status string `json:"status,omitempty"`
	Tools  []Tool `json:"tools,omitempty"`
}

type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema,omitempty"`
}

type mcporterServer struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Tools  []struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		InputSchema json.RawMessage `json:"inputSchema"`
	} `json:"tools"`
}

func ValidName(name string) bool {
	return namePattern.MatchString(name)
}

func DoorDir(homePath string) string {
	return filepath.Join(homePath, "observed", "tool-door")
}

func CatalogPath(homePath string) string {
	return filepath.Join(DoorDir(homePath), catalogFile)
}

func ParseMCPorterList(data []byte, now time.Time) (Catalog, error) {
	var listing struct {
		Servers []mcporterServer `json:"servers"`
	}
	if err := json.Unmarshal(data, &listing); err != nil {
		return Catalog{}, fmt.Errorf("parse mcporter list: %w", err)
	}
	if len(listing.Servers) == 0 {
		var single mcporterServer
		if err := json.Unmarshal(data, &single); err == nil && single.Name != "" {
			listing.Servers = []mcporterServer{single}
		}
	}
	if len(listing.Servers) == 0 {
		return Catalog{}, errors.New("mcporter list has no servers")
	}
	sum := sha256.Sum256(data)
	catalog := Catalog{
		Schema:         CatalogSchema,
		ObservedAt:     now.UTC().Format(time.RFC3339),
		SourceRevision: "sha256:" + hex.EncodeToString(sum[:]),
	}
	for _, src := range listing.Servers {
		if !ValidName(src.Name) {
			continue
		}
		server := Server{Name: src.Name, Status: src.Status}
		for _, tool := range src.Tools {
			if !ValidName(tool.Name) {
				continue
			}
			server.Tools = append(server.Tools, Tool{Name: tool.Name, Description: tool.Description, InputSchema: tool.InputSchema})
		}
		sort.Slice(server.Tools, func(i, j int) bool { return server.Tools[i].Name < server.Tools[j].Name })
		catalog.Servers = append(catalog.Servers, server)
	}
	sort.Slice(catalog.Servers, func(i, j int) bool { return catalog.Servers[i].Name < catalog.Servers[j].Name })
	return catalog, nil
}

func (c Catalog) Lookup(server, tool string) (Tool, bool) {
	for _, s := range c.Servers {
		if s.Name != server {
			continue
		}
		for _, t := range s.Tools {
			if t.Name == tool {
				return t, true
			}
		}
	}
	return Tool{}, false
}

func (c Catalog) ToolCount() int {
	n := 0
	for _, s := range c.Servers {
		n += len(s.Tools)
	}
	return n
}

func (c Catalog) Age(now time.Time) time.Duration {
	observed, err := time.Parse(time.RFC3339, c.ObservedAt)
	if err != nil {
		return 0
	}
	return now.Sub(observed)
}

func LoadCatalog(homePath string) (Catalog, error) {
	data, err := os.ReadFile(CatalogPath(homePath))
	if errors.Is(err, os.ErrNotExist) {
		return Catalog{}, ErrCatalogMissing
	}
	if err != nil {
		return Catalog{}, err
	}
	var catalog Catalog
	if err := json.Unmarshal(data, &catalog); err != nil {
		return Catalog{}, fmt.Errorf("parse tool catalog: %w", err)
	}
	if catalog.Schema != CatalogSchema {
		return Catalog{}, fmt.Errorf("tool catalog schema %q, want %q", catalog.Schema, CatalogSchema)
	}
	return catalog, nil
}

func SaveCatalog(homePath string, catalog Catalog) error {
	data, err := json.MarshalIndent(catalog, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(CatalogPath(homePath), append(data, '\n'))
}

func RefreshCatalog(ctx context.Context, homePath string, bins Binaries, now time.Time) (Catalog, error) {
	if bins.MCPorter == "" {
		return Catalog{}, errors.New("mcporter not found")
	}
	listCtx, cancel := context.WithTimeout(ctx, catalogListTimeout)
	defer cancel()
	out, err := runQuiet(listCtx, bins.MCPorter, "list", "--json")
	if err != nil && len(out) == 0 {
		return Catalog{}, fmt.Errorf("mcporter list: %w", err)
	}
	catalog, err := ParseMCPorterList(out, now)
	if err != nil {
		return Catalog{}, err
	}
	fillSchemas(listCtx, &catalog, func(ctx context.Context, server string) ([]byte, error) {
		serverCtx, cancel := context.WithTimeout(ctx, serverListTimeout)
		defer cancel()
		return runQuiet(serverCtx, bins.MCPorter, "list", server, "--json", "--schema")
	})
	if err := SaveCatalog(homePath, catalog); err != nil {
		return Catalog{}, err
	}
	return catalog, nil
}

func fillSchemas(ctx context.Context, catalog *Catalog, list func(context.Context, string) ([]byte, error)) {
	slots := make(chan struct{}, schemaListParallel)
	var wg sync.WaitGroup
	for i := range catalog.Servers {
		if len(catalog.Servers[i].Tools) == 0 {
			continue
		}
		wg.Add(1)
		go func(server *Server) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			data, err := list(ctx, server.Name)
			if err != nil && len(data) == 0 {
				return
			}
			detailed, err := ParseMCPorterList(data, time.Time{})
			if err != nil || len(detailed.Servers) != 1 || detailed.Servers[0].Name != server.Name {
				return
			}
			schemas := map[string]json.RawMessage{}
			for _, tool := range detailed.Servers[0].Tools {
				schemas[tool.Name] = tool.InputSchema
			}
			for j := range server.Tools {
				if schema, ok := schemas[server.Tools[j].Name]; ok && len(schema) > 0 {
					server.Tools[j].InputSchema = schema
				}
			}
		}(&catalog.Servers[i])
	}
	wg.Wait()
}

func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Chmod(name, 0o644); err != nil {
		os.Remove(name)
		return err
	}
	return os.Rename(name, path)
}
