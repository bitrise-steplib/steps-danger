package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// fakeEnvRepository is an env.Repository backed by a map, standing in for the process environment.
type fakeEnvRepository map[string]string

func (r fakeEnvRepository) Get(key string) string { return r[key] }

func (r fakeEnvRepository) Set(key, value string) error {
	r[key] = value
	return nil
}

func (r fakeEnvRepository) Unset(key string) error {
	delete(r, key)
	return nil
}

func (r fakeEnvRepository) List() []string {
	var envs []string
	for key, value := range r {
		envs = append(envs, key+"="+value)
	}
	return envs
}

func Test_parseConfig(t *testing.T) {
	const repositoryURL = "https://github.com/bitrise-io/sample-apps-ios-simple-objc.git"

	tests := []struct {
		name    string
		envs    fakeEnvRepository
		want    Config
		wantErr string
	}{
		{
			name: "GitHub token",
			envs: fakeEnvRepository{"repository_url": repositoryURL, "github_api_token": "gh-token"},
			want: Config{RepositoryURL: repositoryURL, GithubAPIToken: "gh-token"},
		},
		{
			name: "GitLab token",
			envs: fakeEnvRepository{"repository_url": repositoryURL, "gitlab_api_token": "gl-token"},
			want: Config{RepositoryURL: repositoryURL, GitlabAPIToken: "gl-token"},
		},
		{
			name: "GitHub Enterprise",
			envs: fakeEnvRepository{
				"repository_url":      repositoryURL,
				"github_api_token":    "gh-token",
				"github_host":         "git.corp.com",
				"github_api_base_url": "https://git.corp.com/api/v3",
			},
			want: Config{
				RepositoryURL:    repositoryURL,
				GithubAPIToken:   "gh-token",
				GithubHost:       "git.corp.com",
				GithubAPIBaseURL: "https://git.corp.com/api/v3",
			},
		},
		{
			name:    "missing repository URL",
			envs:    fakeEnvRepository{"github_api_token": "gh-token"},
			wantErr: "issue with input",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseConfig(tt.envs)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func Test_validateInputs(t *testing.T) {
	tests := []struct {
		name    string
		cfg     Config
		wantErr string
	}{
		{
			name: "GitHub token",
			cfg:  Config{GithubAPIToken: "gh-token"},
		},
		{
			name: "GitLab token",
			cfg:  Config{GitlabAPIToken: "gl-token"},
		},
		{
			name: "GitHub Enterprise",
			cfg:  Config{GithubAPIToken: "gh-token", GithubHost: "git.corp.com", GithubAPIBaseURL: "https://git.corp.com/api/v3"},
		},
		{
			name:    "no API token",
			cfg:     Config{},
			wantErr: "none of the API tokens have been set",
		},
		{
			name:    "GitHub Enterprise host without API base URL",
			cfg:     Config{GithubAPIToken: "gh-token", GithubHost: "git.corp.com"},
			wantErr: "set both of the github_host and the github_api_base_url",
		},
		{
			name:    "GitLab API base URL without host",
			cfg:     Config{GitlabAPIToken: "gl-token", GitlabAPIBaseURL: "https://gitlab.corp.com/api/v4"},
			wantErr: "set both of the gitlab_host and the gitlab_api_base_url",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateInputs(tt.cfg)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

func Test_dangerEnvs(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
		want map[string]string
	}{
		{
			name: "GitHub token is passed to danger",
			cfg:  Config{RepositoryURL: "github.com/bitrise-io/repo.git", GithubAPIToken: "gh-token"},
			want: map[string]string{
				"GIT_REPOSITORY_URL":      "github.com/bitrise-io/repo.git",
				"DANGER_GITHUB_API_TOKEN": "gh-token",
			},
		},
		{
			name: "every input is passed to danger",
			cfg: Config{
				RepositoryURL:    "github.com/bitrise-io/repo.git",
				GithubAPIToken:   "gh-token",
				GithubHost:       "git.corp.com",
				GithubAPIBaseURL: "https://git.corp.com/api/v3",
				GitlabAPIToken:   "gl-token",
				GitlabHost:       "gitlab.corp.com",
				GitlabAPIBaseURL: "https://gitlab.corp.com/api/v4",
			},
			want: map[string]string{
				"GIT_REPOSITORY_URL":         "github.com/bitrise-io/repo.git",
				"DANGER_GITHUB_API_TOKEN":    "gh-token",
				"DANGER_GITHUB_HOST":         "git.corp.com",
				"DANGER_GITHUB_API_BASE_URL": "https://git.corp.com/api/v3",
				"DANGER_GITLAB_API_TOKEN":    "gl-token",
				"DANGER_GITLAB_HOST":         "gitlab.corp.com",
				"DANGER_GITLAB_API_BASE_URL": "https://gitlab.corp.com/api/v4",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, dangerEnvs(tt.cfg))
		})
	}
}

func Test_ShouldTrimScheme(t *testing.T) {
	scenarios := []struct {
		input    string
		expected bool
	}{
		{"8", true},
		{"8.0", true},
		{"8.0.0", true},
		{"8.0.4", true},
		{"8.0.5", false},
		{"8.0.6", false},
		{"8.1.0", false},
		{"9", false},
	}

	for _, scenario := range scenarios {
		acutalResult := shouldTrimScheme(scenario.input)
		require.Equal(t, scenario.expected, acutalResult)
	}
}

func Test_trimURLScheme(t *testing.T) {
	tests := []struct {
		name string
		url  string
		want string
	}{
		{
			name: "https scheme is removed",
			url:  "https://github.com/bitrise-io/sample-apps-ios-simple-objc.git",
			want: "github.com/bitrise-io/sample-apps-ios-simple-objc.git",
		},
		{
			name: "ssh scheme is removed",
			url:  "ssh://git@github.com/bitrise-io/sample-apps-ios-simple-objc.git",
			want: "git@github.com/bitrise-io/sample-apps-ios-simple-objc.git",
		},
		{
			name: "ssh scheme with a port is removed",
			url:  "ssh://git@github.com:22/bitrise-io/sample-apps-ios-simple-objc.git",
			want: "git@github.com:22/bitrise-io/sample-apps-ios-simple-objc.git",
		},
		{
			name: "an scp style URL has no scheme to remove",
			url:  "git@github.com:bitrise-io/sample-apps-ios-simple-objc.git",
			want: "git@github.com:bitrise-io/sample-apps-ios-simple-objc.git",
		},
		{
			// The regression: these hosts begin with characters that were in the old cutset, so
			// part of the host name was cut off with the scheme.
			name: "a host starting with a scheme character keeps its name",
			url:  "https://tools.corp.com/bitrise-io/repo.git",
			want: "tools.corp.com/bitrise-io/repo.git",
		},
		{
			name: "a host starting with s keeps its name",
			url:  "https://ssh.example.com/bitrise-io/repo.git",
			want: "ssh.example.com/bitrise-io/repo.git",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, trimURLScheme(tt.url))
		})
	}
}

func Test_getBundlerVersion(t *testing.T) {
	const lockWithBundler = `GEM
  remote: https://rubygems.org/
  specs:
    danger (8.0.5)

DEPENDENCIES
  danger

BUNDLED WITH
   2.4.12
`
	const lockWithoutBundler = `GEM
  remote: https://rubygems.org/
  specs:
    danger (8.0.5)

DEPENDENCIES
  danger
`

	tests := []struct {
		name string
		// lockFileName is the gem lockfile to write, or empty to write none.
		lockFileName string
		lockContent  string
		wantVersion  string
		wantFound    bool
	}{
		{
			// Not an error: bundler is then installed and invoked without a version selector.
			name: "no gem lockfile",
		},
		{
			name:         "Gemfile.lock naming a bundler version",
			lockFileName: "Gemfile.lock",
			lockContent:  lockWithBundler,
			wantVersion:  "2.4.12",
			wantFound:    true,
		},
		{
			name:         "Gemfile.lock without a BUNDLED WITH section",
			lockFileName: "Gemfile.lock",
			lockContent:  lockWithoutBundler,
		},
		{
			// gems.locked is the other name bundler accepts. The v1 helper this replaced only ever
			// looked for Gemfile.lock.
			name:         "gems.locked is honoured too",
			lockFileName: "gems.locked",
			lockContent:  lockWithBundler,
			wantVersion:  "2.4.12",
			wantFound:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			searchDir := t.TempDir()
			if tt.lockFileName != "" {
				require.NoError(t, os.WriteFile(filepath.Join(searchDir, tt.lockFileName), []byte(tt.lockContent), 0600))
			}

			got, err := getBundlerVersion(searchDir)

			require.NoError(t, err)
			require.Equal(t, tt.wantVersion, got.Version)
			require.Equal(t, tt.wantFound, got.Found)
		})
	}
}
