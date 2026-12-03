package payload

import (
	"encoding/json"
	"fmt"

	v1 "github.com/google/go-containerregistry/pkg/v1"
)

// referencesPath is where a release payload records the image of every
// component it ships.
const referencesPath = "release-manifests/image-references"

// References returns the component to image reference map a release
// payload carries. Components are named as their tag in that file:
// "machine-config-operator", "cluster-etcd-operator" and so on.
func References(img v1.Image) (map[string]string, error) {
	data, err := readFile(img, referencesPath)
	if err != nil {
		return nil, fmt.Errorf("the image does not look like a release payload: %w", err)
	}

	var stream struct {
		Spec struct {
			Tags []struct {
				Name string `json:"name"`
				From struct {
					Name string `json:"name"`
				} `json:"from"`
			} `json:"tags"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(data, &stream); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", referencesPath, err)
	}

	references := make(map[string]string, len(stream.Spec.Tags))
	for _, tag := range stream.Spec.Tags {
		if tag.Name != "" && tag.From.Name != "" {
			references[tag.Name] = tag.From.Name
		}
	}
	if len(references) == 0 {
		return nil, fmt.Errorf("%s lists no component images", referencesPath)
	}
	return references, nil
}

// Component returns the image reference of one component of a release.
func Component(references map[string]string, component string) (string, error) {
	if ref, ok := references[component]; ok {
		return ref, nil
	}
	return "", fmt.Errorf("the release has no component %q (run 'kit-ci payload references' to list the %d it has)",
		component, len(references))
}
