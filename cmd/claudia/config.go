package main

import (
	"errors"
	"os"
)

// config comes from the environment. See compose.yaml.
type config struct {
	dataDir      string
	addr         string
	mcpAddr      string
	mcpURL       string // how agents reach the approval endpoint
	domain       string // serve HTTPS for this domain, instead of plain HTTP on addr
	publicURL    string
	password     string
	agentImage   string
	agentNetwork string
	agentMemory  string
	agentCPUs    string
}

func loadConfig() (config, error) {
	c := config{
		dataDir:      env("CLAUDIA_DATA", "/data"),
		addr:         env("CLAUDIA_ADDR", ":8080"),
		mcpAddr:      env("CLAUDIA_MCP_ADDR", ":8081"),
		mcpURL:       env("CLAUDIA_MCP_URL", "http://10.77.0.1:8081/mcp"),
		domain:       os.Getenv("CLAUDIA_DOMAIN"),
		publicURL:    os.Getenv("CLAUDIA_PUBLIC_URL"),
		password:     os.Getenv("CLAUDIA_PASSWORD"),
		agentImage:   env("CLAUDIA_AGENT_IMAGE", "claudia-agent:latest"),
		agentNetwork: env("CLAUDIA_AGENT_NETWORK", "claudia-agents"),
		agentMemory:  env("CLAUDIA_AGENT_MEMORY", "4g"),
		agentCPUs:    env("CLAUDIA_AGENT_CPUS", "2"),
	}
	if c.domain == "" && os.Getenv("CLAUDIA_INSECURE_HTTP") != "1" {
		return c, errors.New("set CLAUDIA_DOMAIN for HTTPS, or CLAUDIA_INSECURE_HTTP=1 to serve plain HTTP behind a tunnel or proxy")
	}
	if c.publicURL == "" && c.domain != "" {
		c.publicURL = "https://" + c.domain
	}
	return c, nil
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
