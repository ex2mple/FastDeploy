package compose

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/ex2mple/FastDeploy/internal/config"

	"gopkg.in/yaml.v3"
)

// httpEntrypoint is the Traefik entrypoint name bound to port 80 by the server
// install (see internal/server/install.go). The HTTP→HTTPS redirect router for
// TLS routes is published on it.
const httpEntrypoint = "web"

type Project struct {
	Services map[string]Service `yaml:"services"`
}

type Service struct {
	Networks NetworkSet `yaml:"networks"`
}

type NetworkSet struct {
	Explicit bool
	Names    []string
}

type overrideFile struct {
	Services map[string]overrideService `yaml:"services"`
	Networks map[string]overrideNetwork `yaml:"networks"`
}

type overrideService struct {
	Networks []string `yaml:"networks,omitempty"`
	Labels   []string `yaml:"labels,omitempty"`
	EnvFile  []string `yaml:"env_file,omitempty"`
}

type overrideNetwork struct {
	External bool `yaml:"external"`
}

func ParseProject(data []byte) (Project, error) {
	var project Project
	if err := yaml.Unmarshal(data, &project); err != nil {
		return Project{}, err
	}
	if len(project.Services) == 0 {
		return Project{}, fmt.Errorf("compose project must define at least one service")
	}
	return project, nil
}

func GenerateOverride(plan config.Plan, project Project, envFile string) ([]byte, error) {
	if len(project.Services) == 0 {
		return nil, fmt.Errorf("compose project must define at least one service")
	}

	out := overrideFile{
		Services: map[string]overrideService{},
		Networks: map[string]overrideNetwork{
			config.DefaultProxyNetwork: {External: true},
		},
	}

	for _, serviceName := range sortedServiceNames(project.Services) {
		if envFile == "" {
			continue
		}
		service := out.Services[serviceName]
		service.EnvFile = []string{envFile}
		out.Services[serviceName] = service
	}

	for _, route := range plan.Routes {
		baseService, ok := project.Services[route.Service]
		if !ok {
			return nil, fmt.Errorf("route %q references missing compose service %q", route.Name, route.Service)
		}
		if strings.Contains(route.Host, "`") || strings.Contains(route.PathPrefix, "`") {
			return nil, fmt.Errorf("route %q contains unsupported backtick in rule value", route.Name)
		}

		service := out.Services[route.Service]
		service.Networks = mergeStringSet(service.Networks, networksToAdd(baseService.Networks))
		service.Labels = mergeStringSet(service.Labels, routeLabels(route))
		out.Services[route.Service] = service
	}

	for name, service := range out.Services {
		sort.Strings(service.Networks)
		sort.Strings(service.Labels)
		out.Services[name] = service
	}

	data, err := yaml.Marshal(out)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func (n *NetworkSet) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.SequenceNode:
		n.Explicit = true
		n.Names = make([]string, 0, len(value.Content))
		for _, item := range value.Content {
			if item.Kind != yaml.ScalarNode || item.Value == "" {
				return fmt.Errorf("service networks sequence must contain names")
			}
			n.Names = append(n.Names, item.Value)
		}
	case yaml.MappingNode:
		n.Explicit = true
		n.Names = make([]string, 0, len(value.Content)/2)
		for i := 0; i < len(value.Content); i += 2 {
			key := value.Content[i]
			if key.Value == "" {
				return fmt.Errorf("service networks mapping must contain names")
			}
			n.Names = append(n.Names, key.Value)
		}
	case 0:
		return nil
	default:
		return fmt.Errorf("service networks must be a sequence or mapping")
	}
	return nil
}

func networksToAdd(existing NetworkSet) []string {
	if !existing.Explicit {
		return []string{"default", config.DefaultProxyNetwork}
	}
	if contains(existing.Names, config.DefaultProxyNetwork) {
		return nil
	}
	return []string{config.DefaultProxyNetwork}
}

func routeLabels(route config.NormalizedRoute) []string {
	router := "traefik.http.routers." + route.Name
	service := "traefik.http.services." + route.Name

	labels := []string{
		"traefik.enable=true",
		"traefik.docker.network=" + config.DefaultProxyNetwork,
		router + ".rule=" + routeRule(route),
		router + ".entrypoints=" + route.Entrypoint,
		router + ".service=" + route.Name,
		service + ".loadbalancer.server.port=" + strconv.Itoa(route.Port),
	}
	if route.TLS.Enabled {
		labels = append(labels, router+".tls=true")
		if route.TLS.CertResolver != "" {
			labels = append(labels, router+".tls.certresolver="+route.TLS.CertResolver)
		}
		if route.TLS.Options != "" {
			labels = append(labels, router+".tls.options="+route.TLS.Options)
		}
		for i, domain := range route.TLS.Domains {
			prefix := fmt.Sprintf("%s.tls.domains[%d]", router, i)
			labels = append(labels, prefix+".main="+domain.Main)
			if len(domain.SANs) > 0 {
				labels = append(labels, prefix+".sans="+strings.Join(domain.SANs, ","))
			}
		}
		// For a TLS route, also publish a companion router on the HTTP entrypoint
		// that redirects to HTTPS. Without it, plain http:// requests for this host
		// land on the web entrypoint where no router matches and Traefik returns
		// 404/503. The ACME HTTP-01 challenge keeps working because Traefik serves
		// challenge requests ahead of user routers. The redirect router carries no
		// TLS and no user middlewares — it only bounces the scheme.
		httpRouter := "traefik.http.routers." + route.Name + "-http"
		redirect := "traefik.http.middlewares." + route.Name + "-https-redirect"
		labels = append(labels,
			httpRouter+".rule="+routeRule(route),
			httpRouter+".entrypoints="+httpEntrypoint,
			httpRouter+".middlewares="+route.Name+"-https-redirect",
			// Every Traefik router must reference a service or it is dropped as
			// invalid, even one that only redirects. Point at the same backend; the
			// redirect middleware fires before the service is ever contacted.
			httpRouter+".service="+route.Name,
			redirect+".redirectscheme.scheme=https",
			redirect+".redirectscheme.permanent=true",
		)
	}
	if len(route.Middlewares) > 0 {
		labels = append(labels, router+".middlewares="+strings.Join(route.Middlewares, ","))
	}
	return labels
}

func routeRule(route config.NormalizedRoute) string {
	rule := "Host(`" + route.Host + "`)"
	if route.PathPrefix != "" {
		rule += " && PathPrefix(`" + route.PathPrefix + "`)"
	}
	return rule
}

func sortedServiceNames(services map[string]Service) []string {
	names := make([]string, 0, len(services))
	for name := range services {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func mergeStringSet(base []string, next []string) []string {
	seen := map[string]struct{}{}
	merged := make([]string, 0, len(base)+len(next))
	for _, value := range append(base, next...) {
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		merged = append(merged, value)
	}
	return merged
}

func contains(values []string, needle string) bool {
	for _, value := range values {
		if value == needle {
			return true
		}
	}
	return false
}
