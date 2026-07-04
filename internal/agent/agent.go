package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/ex2mple/FastDeploy/internal/config"
	"github.com/ex2mple/FastDeploy/internal/deploy"
	"github.com/ex2mple/FastDeploy/internal/envstore"
	"github.com/ex2mple/FastDeploy/internal/gitkey"
	"github.com/ex2mple/FastDeploy/internal/version"
)

const ProtocolVersion = 1

type Request struct {
	Protocol int          `json:"protocol"`
	Command  string       `json:"command"`
	Plan     *config.Plan `json:"plan,omitempty"`
	Env      *EnvRequest  `json:"env,omitempty"`
	Git      *GitRequest  `json:"git,omitempty"`
}

type Response struct {
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	Message string `json:"message,omitempty"`
}

type EnvRequest struct {
	App     string `json:"app"`
	Profile string `json:"profile"`
	Content string `json:"content,omitempty"`
	Key     string `json:"key,omitempty"`
	Value   string `json:"value,omitempty"`
}

type GitRequest struct {
	App  string `json:"app"`
	Repo string `json:"repo,omitempty"`
}

func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "version", "--version":
			fmt.Fprintf(stdout, "fastdeployd %s protocol=%d\n", version.Build(), ProtocolVersion)
			return 0
		case "help", "--help", "-h":
			printHelp(stdout)
			return 0
		}
	}

	req, err := DecodeRequest(stdin)
	if err != nil {
		writeResponse(stdout, Response{OK: false, Error: err.Error()})
		return 1
	}

	resp := HandleWithTrace(context.Background(), req, stderr)
	writeResponse(stdout, resp)
	if !resp.OK {
		return 1
	}
	return 0
}

func DecodeRequest(reader io.Reader) (Request, error) {
	var req Request
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		return Request{}, fmt.Errorf("decode request: %w", err)
	}
	if req.Protocol != ProtocolVersion {
		return Request{}, fmt.Errorf("unsupported protocol %d; run fd server install to update fastdeployd", req.Protocol)
	}
	if req.Command == "" {
		return Request{}, errors.New("command is required")
	}
	return req, nil
}

func EncodeRequest(writer io.Writer, req Request) error {
	if req.Protocol == 0 {
		req.Protocol = ProtocolVersion
	}
	encoder := json.NewEncoder(writer)
	encoder.SetIndent("", "  ")
	return encoder.Encode(req)
}

func Handle(ctx context.Context, req Request) Response {
	return HandleWithTrace(ctx, req, nil)
}

func HandleWithTrace(ctx context.Context, req Request, trace io.Writer) Response {
	switch req.Command {
	case "ping":
		return Response{OK: true, Message: "pong"}
	case "validate-plan":
		if req.Plan == nil {
			return Response{OK: false, Error: "plan is required"}
		}
		if req.Plan.App.Name == "" || req.Plan.Target.Name == "" {
			return Response{OK: false, Error: "plan app and target are required"}
		}
		return Response{OK: true, Message: "plan accepted"}
	case "deploy":
		if req.Plan == nil {
			return Response{OK: false, Error: "plan is required"}
		}
		summary, err := deploy.Run(ctx, *req.Plan, deploy.Options{Trace: trace})
		if err != nil {
			return Response{OK: false, Error: err.Error()}
		}
		return Response{
			OK:      true,
			Message: fmt.Sprintf("deployed %s/%s as Compose project %s", summary.App, summary.Target, summary.Project),
		}
	case "status":
		if req.Plan == nil {
			return Response{OK: false, Error: "plan is required"}
		}
		status, err := deploy.Status(ctx, *req.Plan, deploy.Options{Trace: trace})
		if err != nil {
			return Response{OK: false, Error: err.Error()}
		}
		return Response{OK: true, Message: status}
	case "logs":
		if req.Plan == nil {
			return Response{OK: false, Error: "plan is required"}
		}
		logs, err := deploy.Logs(ctx, *req.Plan, deploy.Options{Trace: trace}, "100")
		if err != nil {
			return Response{OK: false, Error: err.Error()}
		}
		return Response{OK: true, Message: logs}
	case "list":
		if req.Plan == nil {
			return Response{OK: false, Error: "plan is required"}
		}
		output, err := deploy.List(ctx, *req.Plan, deploy.Options{Trace: trace})
		if err != nil {
			return Response{OK: false, Error: err.Error()}
		}
		return Response{OK: true, Message: output}
	case "restart":
		if req.Plan == nil {
			return Response{OK: false, Error: "plan is required"}
		}
		output, err := deploy.Restart(ctx, *req.Plan, deploy.Options{Trace: trace})
		if err != nil {
			return Response{OK: false, Error: err.Error()}
		}
		return Response{OK: true, Message: output}
	case "stop":
		if req.Plan == nil {
			return Response{OK: false, Error: "plan is required"}
		}
		output, err := deploy.Stop(ctx, *req.Plan, deploy.Options{Trace: trace})
		if err != nil {
			return Response{OK: false, Error: err.Error()}
		}
		return Response{OK: true, Message: output}
	case "env-push":
		if req.Env == nil {
			return Response{OK: false, Error: "env payload is required"}
		}
		if err := (envstore.Store{}).Push(req.Env.App, req.Env.Profile, []byte(req.Env.Content)); err != nil {
			return Response{OK: false, Error: err.Error()}
		}
		return Response{OK: true, Message: fmt.Sprintf("pushed env profile %s/%s", req.Env.App, req.Env.Profile)}
	case "env-list":
		if req.Env == nil {
			return Response{OK: false, Error: "env payload is required"}
		}
		keys, err := (envstore.Store{}).List(req.Env.App, req.Env.Profile)
		if err != nil {
			return Response{OK: false, Error: err.Error()}
		}
		if len(keys) == 0 {
			return Response{OK: true, Message: "no env values set"}
		}
		return Response{OK: true, Message: strings.Join(keys, "\n")}
	case "secret-set":
		if req.Env == nil {
			return Response{OK: false, Error: "env payload is required"}
		}
		if err := (envstore.Store{}).SetSecret(req.Env.App, req.Env.Profile, req.Env.Key, req.Env.Value); err != nil {
			return Response{OK: false, Error: err.Error()}
		}
		return Response{OK: true, Message: fmt.Sprintf("set secret %s in env profile %s/%s", req.Env.Key, req.Env.App, req.Env.Profile)}
	case "git-key-create":
		if req.Git == nil {
			return Response{OK: false, Error: "git payload is required"}
		}
		publicKey, err := (gitkey.Store{Runner: deploy.OSRunner{Trace: trace}}).Create(ctx, req.Git.App)
		if err != nil {
			return Response{OK: false, Error: err.Error()}
		}
		return Response{OK: true, Message: strings.TrimSpace(publicKey)}
	case "git-key-show":
		if req.Git == nil {
			return Response{OK: false, Error: "git payload is required"}
		}
		publicKey, err := (gitkey.Store{}).Show(req.Git.App)
		if err != nil {
			return Response{OK: false, Error: err.Error()}
		}
		return Response{OK: true, Message: strings.TrimSpace(publicKey)}
	case "git-test":
		if req.Git == nil {
			return Response{OK: false, Error: "git payload is required"}
		}
		if err := (gitkey.Store{Runner: deploy.OSRunner{Trace: trace}}).Test(ctx, req.Git.App, req.Git.Repo); err != nil {
			return Response{OK: false, Error: err.Error()}
		}
		return Response{OK: true, Message: fmt.Sprintf("git access OK for %s", req.Git.App)}
	default:
		return Response{OK: false, Error: fmt.Sprintf("unknown agent command %q", req.Command)}
	}
}

func DecodeResponse(reader io.Reader) (Response, error) {
	var resp Response
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&resp); err != nil {
		return Response{}, fmt.Errorf("decode response: %w", err)
	}
	return resp, nil
}

func writeResponse(writer io.Writer, resp Response) {
	encoder := json.NewEncoder(writer)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(resp)
}

func printHelp(stdout io.Writer) {
	fmt.Fprint(stdout, `fastdeployd

Usage:
  fastdeployd version
  fastdeployd < request.json

The request body is a versioned JSON payload. The server helper is stateless and
exits after handling one command.

`)
}
