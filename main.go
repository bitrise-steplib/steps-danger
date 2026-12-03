package main

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/Masterminds/semver"
	"github.com/bitrise-io/go-steputils/v2/ruby"
	"github.com/bitrise-io/go-steputils/v2/stepconf"
	"github.com/bitrise-io/go-utils/v2/command"
	"github.com/bitrise-io/go-utils/v2/env"
	"github.com/bitrise-io/go-utils/v2/log"
	"github.com/kballard/go-shellquote"
)

var logger = log.NewLogger()

// Config ...
type Config struct {
	RepositoryURL     string `env:"repository_url,required"`
	AdditionalOptions string `env:"additional_options"`

	GithubAPIToken   stepconf.Secret `env:"github_api_token"`
	GithubHost       string          `env:"github_host"`
	GithubAPIBaseURL string          `env:"github_api_base_url"`

	GitlabAPIToken   stepconf.Secret `env:"gitlab_api_token"`
	GitlabHost       string          `env:"gitlab_host"`
	GitlabAPIBaseURL string          `env:"gitlab_api_base_url"`
}

// parseConfig reads the Step inputs from envRepository.
func parseConfig(envRepository env.Repository) (Config, error) {
	var cfg Config
	if err := stepconf.NewInputParser(envRepository).Parse(&cfg); err != nil {
		return Config{}, fmt.Errorf("issue with input: %w", err)
	}

	return cfg, nil
}

func validateInputs(cfg Config) error {
	if cfg.GithubAPIToken == "" && cfg.GitlabAPIToken == "" {
		return errors.New("none of the API tokens have been set. If you want to use GitHub you need to set github_api_token. If you want to use GitLab you need to set gitlab_api_token")
	}

	// GitHub enterprise
	if (cfg.GithubHost != "" || cfg.GithubAPIBaseURL != "") && (cfg.GithubHost == "" || cfg.GithubAPIBaseURL == "") {
		return errors.New("if you want to use GitHub Enterprise you need to set both of the github_host and the github_api_base_url")
	}

	// GitLab enterprise
	if (cfg.GitlabHost != "" || cfg.GitlabAPIBaseURL != "") && (cfg.GitlabHost == "" || cfg.GitlabAPIBaseURL == "") {
		return errors.New("if you want to use GitLab Enterprise you need to set both of the gitlab_host and the gitlab_api_base_url")
	}

	return nil
}

// dangerEnvs maps the config to the env vars danger reads. Empty values are left out, so they don't
// override anything already set in the environment.
func dangerEnvs(cfg Config) map[string]string {
	envs := map[string]string{}
	for key, value := range map[string]string{
		"GIT_REPOSITORY_URL":         cfg.RepositoryURL,
		"DANGER_GITHUB_API_TOKEN":    string(cfg.GithubAPIToken),
		"DANGER_GITHUB_HOST":         cfg.GithubHost,
		"DANGER_GITHUB_API_BASE_URL": cfg.GithubAPIBaseURL,
		"DANGER_GITLAB_API_TOKEN":    string(cfg.GitlabAPIToken),
		"DANGER_GITLAB_HOST":         cfg.GitlabHost,
		"DANGER_GITLAB_API_BASE_URL": cfg.GitlabAPIBaseURL,
	} {
		if value != "" {
			envs[key] = value
		}
	}

	return envs
}

func failf(format string, v ...interface{}) {
	logger.Errorf(format, v...)
	os.Exit(1)
}

// stdOpts returns the command options the Step's commands share.
func stdOpts() *command.Opts {
	return &command.Opts{
		Stdout: os.Stdout,
		Stderr: os.Stderr,
	}
}

// getBundlerVersion returns the bundler version the gem lockfile in searchDir was created with.
// A missing or unreadable lockfile is not an error: bundler is then installed and invoked without a
// version selector, which is what this Step did before too.
func getBundlerVersion(searchDir string) (ruby.Version, error) {
	lockFileContent, err := ruby.GemFileLockContent(searchDir)
	if err != nil {
		if errors.Is(err, ruby.ErrGemLockNotFound) {
			logger.Warnf("No gem lockfile found in %s", searchDir)
		} else {
			logger.Warnf("Could not read the gem lockfile: %s", err)
		}
		logger.Infof("Using unspecified bundler version")

		return ruby.Version{}, nil
	}

	return ruby.ParseBundlerVersion(lockFileContent)
}

func main() {
	envRepository := env.NewRepository()

	cfg, err := parseConfig(envRepository)
	if err != nil {
		failf("%s", err)
	}

	cmdFactory := command.NewFactory(envRepository)
	cmdLocator := env.NewCommandLocator()

	rubyFactory, err := ruby.NewCommandFactory(cmdFactory, cmdLocator, logger)
	if err != nil {
		failf("Failed to check the Ruby installation: %s", err)
	}
	rubyEnvironment := ruby.NewEnvironment(rubyFactory, cmdLocator, logger)

	cfg.RepositoryURL = trimScheme(cmdFactory, cfg.RepositoryURL)

	stepconf.Print(cfg)
	logger.Println()

	if err := validateInputs(cfg); err != nil {
		failf("%s", err)
	}

	//
	// Set local envs for the step
	for key, value := range dangerEnvs(cfg) {
		if err := os.Setenv(key, value); err != nil {
			failf("Failed to set env %s: %s", key, err)
		}
	}

	//
	// Check dependencies
	logger.Infof("Checking dependencies")
	logger.Printf("Bundler...")

	bundlerVersion, err := getBundlerVersion(".")
	if err != nil {
		failf("Could not determine required bundler version: %s", err)
	}

	if ok, err := rubyEnvironment.IsGemInstalled("bundler", bundlerVersion.Version); err != nil {
		failf("Failed to check bundler: %s", err)
	} else if !ok {
		logger.Warnf(`Bundler is not installed`)
		logger.Println()
		logger.Printf("Installing Bundler")

		// force = true: in some configurations `bundler _1.2.3_` reports "Command not found" until
		// bundler is reinstalled.
		installBundlerCommands := rubyFactory.CreateGemInstall("bundler", bundlerVersion.Version, false, true, stdOpts())

		for _, installBundlerCommand := range installBundlerCommands {
			logger.Donef("$ %s", installBundlerCommand.PrintableCommandArgs())
			logger.Println()

			if err := installBundlerCommand.Run(); err != nil {
				failf("Failed to install bundler: %s", err)
			}
		}
	}
	logger.Printf("Bundler installed")

	//
	// Danger
	logger.Println()
	logger.Infof("Installing dependencies from your gem file")

	cmd := rubyFactory.CreateBundleInstall(bundlerVersion.Version, stdOpts())
	logger.Printf("$ %s", cmd.PrintableCommandArgs())

	if err := cmd.Run(); err != nil {
		failf("Failed to run bundle install: %s", err)
	}

	logger.Println()
	logger.Infof("Running danger")

	additionalOptions, err := shellquote.Split(cfg.AdditionalOptions)
	if err != nil {
		failf("Failed to shell-quote additional options (%s): %s", cfg.AdditionalOptions, err)
	}

	cmd = rubyFactory.CreateBundleExec("danger", additionalOptions, bundlerVersion.Version, stdOpts())
	logger.Printf("$ %s", cmd.PrintableCommandArgs())

	if err := cmd.Run(); err != nil {
		failf("Failed to run bundle exec danger: %s", err)
	}

	logger.Println()
	logger.Donef("Done")
}

// trimScheme trims the URL if danger version is <8.0.5
func trimScheme(cmdFactory command.Factory, url string) string {
	cmd := cmdFactory.Create("danger", []string{"--version"}, nil)
	logger.Printf("$ %s", cmd.PrintableCommandArgs())

	dangerVersion, err := cmd.RunAndReturnTrimmedCombinedOutput()
	if err != nil {
		logger.Errorf("Could not determine danger vesion: %s", err)
		return url
	}

	logger.Printf("Found danger version: %s", dangerVersion)

	if shouldTrimScheme(dangerVersion) {
		return trimURLScheme(url)
	}

	return url
}

// trimURLScheme removes the scheme from a repository URL, if it has one.
func trimURLScheme(url string) string {
	const schemeSeparator = "://"

	if i := strings.Index(url, schemeSeparator); i >= 0 {
		return url[i+len(schemeSeparator):]
	}

	return url
}

func shouldTrimScheme(rawDangerVersion string) bool {
	dangerVersion, err := semver.NewVersion(rawDangerVersion)
	if err != nil {
		logger.Errorf("Could not parse danger vesion: %s", err)
		return false
	}

	versionConstraint, err := semver.NewConstraint("<8.0.5")
	if err != nil {
		logger.Errorf("Could not parse version constraint: %s", err)
		return false
	}

	return versionConstraint.Check(dangerVersion)
}
