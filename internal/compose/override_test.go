package compose

import (
	"strings"
	"testing"

	"github.com/ex2mple/FastDeploy/internal/config"

	"gopkg.in/yaml.v3"
)

func TestGenerateOverrideAddsTraefikLabelsAndEnvFile(t *testing.T) {
	project, err := ParseProject([]byte(`services:
  web:
    image: nginx
  worker:
    image: busybox
`))
	if err != nil {
		t.Fatalf("ParseProject() error = %v", err)
	}

	plan := config.Plan{
		Routes: []config.NormalizedRoute{
			{
				Name:       "shop-production-web",
				Host:       "shop.example.com",
				Service:    "web",
				Port:       3000,
				PathPrefix: "/app",
				Entrypoint: "websecure",
				TLS: config.RouteTLS{
					Enabled:      true,
					CertResolver: "letsencrypt",
				},
				Middlewares: []string{"compress@file"},
			},
		},
	}

	data, err := GenerateOverride(plan, project, "/var/lib/fast-deploy/generated/shop/production/env.env")
	if err != nil {
		t.Fatalf("GenerateOverride() error = %v", err)
	}

	var out overrideFile
	if err := yaml.Unmarshal(data, &out); err != nil {
		t.Fatalf("yaml.Unmarshal() error = %v\n%s", err, data)
	}

	web := out.Services["web"]
	assertStringSet(t, web.Networks, []string{"default", "fastdeploy_proxy"})
	assertStringSet(t, web.EnvFile, []string{"/var/lib/fast-deploy/generated/shop/production/env.env"})
	assertContains(t, web.Labels, "traefik.enable=true")
	assertContains(t, web.Labels, "traefik.docker.network=fastdeploy_proxy")
	assertContains(t, web.Labels, "traefik.http.routers.shop-production-web.rule=Host(`shop.example.com`) && PathPrefix(`/app`)")
	assertContains(t, web.Labels, "traefik.http.routers.shop-production-web.entrypoints=websecure")
	assertContains(t, web.Labels, "traefik.http.routers.shop-production-web.tls=true")
	assertContains(t, web.Labels, "traefik.http.routers.shop-production-web.tls.certresolver=letsencrypt")
	assertContains(t, web.Labels, "traefik.http.routers.shop-production-web.middlewares=compress@file")
	assertContains(t, web.Labels, "traefik.http.services.shop-production-web.loadbalancer.server.port=3000")
	// TLS route also gets an HTTP→HTTPS redirect router on the web entrypoint.
	assertContains(t, web.Labels, "traefik.http.routers.shop-production-web-http.rule=Host(`shop.example.com`) && PathPrefix(`/app`)")
	assertContains(t, web.Labels, "traefik.http.routers.shop-production-web-http.entrypoints=web")
	assertContains(t, web.Labels, "traefik.http.routers.shop-production-web-http.middlewares=shop-production-web-https-redirect")
	assertContains(t, web.Labels, "traefik.http.routers.shop-production-web-http.service=shop-production-web")
	assertContains(t, web.Labels, "traefik.http.middlewares.shop-production-web-https-redirect.redirectscheme.scheme=https")
	assertContains(t, web.Labels, "traefik.http.middlewares.shop-production-web-https-redirect.redirectscheme.permanent=true")

	worker := out.Services["worker"]
	assertStringSet(t, worker.EnvFile, []string{"/var/lib/fast-deploy/generated/shop/production/env.env"})
	if len(worker.Networks) != 0 {
		t.Fatalf("worker networks = %#v, want none", worker.Networks)
	}
	if _, ok := out.Networks["fastdeploy_proxy"]; !ok {
		t.Fatalf("fastdeploy_proxy network missing from override")
	}
}

func TestGenerateOverrideDoesNotAttachDefaultWhenServiceHasCustomNetworks(t *testing.T) {
	project, err := ParseProject([]byte(`services:
  web:
    image: nginx
    networks:
      - backend
networks:
  backend: {}
`))
	if err != nil {
		t.Fatalf("ParseProject() error = %v", err)
	}

	plan := config.Plan{
		Routes: []config.NormalizedRoute{
			{
				Name:       "shop-production-web",
				Host:       "shop.example.com",
				Service:    "web",
				Port:       3000,
				Entrypoint: "web",
				TLS:        config.RouteTLS{Enabled: false},
			},
		},
	}

	data, err := GenerateOverride(plan, project, "")
	if err != nil {
		t.Fatalf("GenerateOverride() error = %v", err)
	}

	var out overrideFile
	if err := yaml.Unmarshal(data, &out); err != nil {
		t.Fatalf("yaml.Unmarshal() error = %v\n%s", err, data)
	}

	web := out.Services["web"]
	assertStringSet(t, web.Networks, []string{"fastdeploy_proxy"})
	if contains(web.Networks, "default") {
		t.Fatalf("web networks = %#v, default network should not be added for custom-network service", web.Networks)
	}
	// A non-TLS route must not emit an HTTP→HTTPS redirect router.
	for _, label := range web.Labels {
		if strings.Contains(label, "redirectscheme") || strings.Contains(label, "-http.") {
			t.Fatalf("non-TLS route should not have a redirect router, found %q", label)
		}
	}
}

func TestGenerateOverrideRejectsMissingRouteService(t *testing.T) {
	project, err := ParseProject([]byte(`services:
  web:
    image: nginx
`))
	if err != nil {
		t.Fatalf("ParseProject() error = %v", err)
	}

	_, err = GenerateOverride(config.Plan{
		Routes: []config.NormalizedRoute{
			{Name: "missing", Host: "example.com", Service: "api", Port: 8080},
		},
	}, project, "")
	if err == nil || !strings.Contains(err.Error(), `missing compose service "api"`) {
		t.Fatalf("GenerateOverride() error = %v, want missing service error", err)
	}
}

func assertContains(t *testing.T, values []string, want string) {
	t.Helper()
	for _, value := range values {
		if value == want {
			return
		}
	}
	t.Fatalf("%q not found in %#v", want, values)
}

func assertStringSet(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
	for _, value := range want {
		if !contains(got, value) {
			t.Fatalf("got %#v, want %#v", got, want)
		}
	}
}
