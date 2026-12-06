package cli

import "strings"

// UpdateRefusal is official update_contract.UpdateRefusal (fixture-only; no receipt write).
type UpdateRefusal struct {
	Code          string
	Message       string
	UpdateCommand string
}

// Official steward names (hermes_cli.steward).
const (
	StewardDesktop   = "desktop-app"
	StewardDocker    = "docker"
	StewardNix       = "nix"
	StewardAptTermux = "apt-termux"
)

// CommitBuildRefuseMessage is official COMMIT_BUILD_REFUSE_MESSAGE.
const CommitBuildRefuseMessage = `This build doesn't get updates. Ask the developer who gave it to you for a new build.`

// DockerUpdateRefuseMessage is official _DOCKER_UPDATE_MESSAGE.
const DockerUpdateRefuseMessage = "\u2717 ``hermes update`` doesn't apply inside the Docker container.\n\nHermes Agent runs as a published image (nousresearch/hermes-agent), not a\ngit checkout \u2014 the container has no working tree to pull into.  Update by\npulling a fresh image and restarting your container instead:\n\n  docker pull nousresearch/hermes-agent:latest\n  # then restart whatever started the container, e.g.:\n  docker compose up -d --force-recreate hermes-agent\n  # or, for ad-hoc runs, exit the current container and `docker run` again\n\nVerify the new version after restart:\n  docker run --rm nousresearch/hermes-agent:latest --version\n\nNotes:\n  \u2022 If you pinned a specific tag (e.g. ``:v0.14.0``) the ``:latest`` tag\n    won't move your container \u2014 pull the newer tag you actually want, or\n    switch to ``:latest`` / ``:main`` for rolling updates.  See available\n    tags at https://hub.docker.com/r/nousresearch/hermes-agent/tags\n  \u2022 On a ``-desktop`` tag (the one carrying Bot Screen)?  Keep the suffix:\n    the unsuffixed image has no Xvnc/Xfce and no sudo to add them, so\n    pulling it stops the bots' screens from starting.\n  \u2022 Your config and session history live under ``$HERMES_HOME`` (``/opt/data``\n    in the container, typically bind-mounted from the host) and persist\n    across image upgrades \u2014 re-pulling doesn't lose any state.\n  \u2022 Running a fork?  Build your own image with this repo's ``Dockerfile``\n    and replace the ``docker pull`` step with your build/push pipeline."

// NixUpdateRefuseCommand is official _NIX_UPDATE_MSG.
const NixUpdateRefuseCommand = `Update Hermes through the Nix source that installed it `

// SourceOnTermuxUpdateMessage is official SOURCE_ON_TERMUX_UPDATE_MESSAGE.
const SourceOnTermuxUpdateMessage = "\u2717 This Hermes is a source checkout running under Termux.\n\nSource installs are not supported on Termux \u2014 `hermes update` would\nbuild Python packages on the device. Switch to the APT package:\n  pkg install hermes-agent"

// SourceOnTermuxUpdateCommand is official SOURCE_ON_TERMUX_UPDATE_COMMAND.
const SourceOnTermuxUpdateCommand = `pkg install hermes-agent`

var stewardUpdateMessages = map[string]string{
	"desktop-app": `✗ This Hermes runs from inside the desktop app bundle.

Manage updates from within the desktop app.
Prefer a self-managed source install? See:
  https://hermes-agent.nousresearch.com/docs/user-guide/switching-to-source`,
	"nix": `✗ This Hermes runs from the Nix store.

The store path is immutable. Update through your flake:
  nix flake update && rebuild your profile or system`,
	"apt-termux": `✗ This Hermes runs from a Termux APT package.

The package manager owns the code tree. Update with:
  pkg upgrade hermes-agent`,
}

const stewardUpdateFallback = "\u2717 This Hermes install is managed by {steward}.\n\nThe tree has no git checkout, so `hermes update` cannot update it.\nUpdate it with the tool that installed it."

// StewardUpdateMessage is official steward_update_message (no disk).
func StewardUpdateMessage(steward string) string {
	if m, ok := stewardUpdateMessages[steward]; ok {
		return m
	}
	return strings.ReplaceAll(stewardUpdateFallback, "{steward}", steward)
}

// RecommendedUpdateCommandForMethod is official recommended_update_command_for_method.
func RecommendedUpdateCommandForMethod(method string) string {
	switch method {
	case "docker":
		return "docker pull nousresearch/hermes-agent:latest"
	case "apt":
		return "pkg upgrade hermes-agent"
	case "nix", "nixos", "home-manager":
		return NixUpdateRefuseCommand
	default:
		return "hermes update"
	}
}

// CommitBuildRefuse is evaluate_update_admission's commit-build branch (no stamp read).
func CommitBuildRefuse() UpdateRefusal {
	return UpdateRefusal{Code: "commit-build", Message: CommitBuildRefuseMessage, UpdateCommand: ""}
}

// ImageMarkerInvalidRefuse is the malformed provenance marker refuse.
// errDetail must be a TESTONLY fixture — never echo real marker paths or secrets.
func ImageMarkerInvalidRefuse(errDetail string) UpdateRefusal {
	cmd := RecommendedUpdateCommandForMethod("docker")
	msg := "✗ This install is image-managed, but its provenance " +
		"marker is invalid (" + errDetail + ").\n" +
		"  In-place update is disabled. Update by pulling a " +
		"new image:\n    " + cmd
	return UpdateRefusal{Code: "image-marker-invalid", Message: msg, UpdateCommand: cmd}
}

// refusalForMethod mirrors update_contract._refusal (message=None).
func refusalForMethod(code, method string) UpdateRefusal {
	cmd := RecommendedUpdateCommandForMethod(method)
	msg := cmd
	if method == "docker" {
		msg = DockerUpdateRefuseMessage
	}
	return UpdateRefusal{Code: code, Message: msg, UpdateCommand: cmd}
}

// ImageMarkerRefuse is a valid image-provenance refuse for manager method (fixture).
func ImageMarkerRefuse(manager string) UpdateRefusal {
	return refusalForMethod("image-marker", manager)
}

// StewardRefuse is official _steward_refusal over a fixture steward name.
func StewardRefuse(steward string) UpdateRefusal {
	switch steward {
	case StewardDocker:
		return refusalForMethod(steward, "docker")
	case StewardNix:
		cmd := RecommendedUpdateCommandForMethod("nix")
		return UpdateRefusal{Code: steward, Message: StewardUpdateMessage(steward), UpdateCommand: cmd}
	case StewardAptTermux:
		cmd := RecommendedUpdateCommandForMethod("apt")
		return UpdateRefusal{Code: steward, Message: StewardUpdateMessage(steward), UpdateCommand: cmd}
	case StewardDesktop:
		return UpdateRefusal{
			Code:          steward,
			Message:       StewardUpdateMessage(steward),
			UpdateCommand: "Manage updates from within the desktop app",
		}
	default:
		return UpdateRefusal{
			Code:          steward,
			Message:       StewardUpdateMessage(steward),
			UpdateCommand: "update via " + steward,
		}
	}
}

// SourceOnTermuxRefuse is evaluate_update_admission's Termux source-checkout refuse.
func SourceOnTermuxRefuse() UpdateRefusal {
	return UpdateRefusal{
		Code:          StewardAptTermux,
		Message:       SourceOnTermuxUpdateMessage,
		UpdateCommand: SourceOnTermuxUpdateCommand,
	}
}

// DetectMethodRefuse is layer-3 heuristic refuse for docker/nix/apt (fixture method).
func DetectMethodRefuse(method string) *UpdateRefusal {
	switch method {
	case "docker":
		r := refusalForMethod("docker", "docker")
		return &r
	case "apt":
		r := refusalForMethod("apt", "apt")
		return &r
	case "nix", "nixos", "home-manager":
		r := refusalForMethod("nix", method)
		return &r
	default:
		return nil
	}
}

// RefusalReceiptDetail is record_refusal_receipt's detail string (no receipt write).
func RefusalReceiptDetail(r UpdateRefusal) string {
	detail := "not updatable in place (" + r.Code + ")"
	if r.UpdateCommand != "" {
		detail += "; use: " + r.UpdateCommand
	} else {
		detail += "; " + r.Message
	}
	return detail
}

// PlanUpdateAdmission mirrors evaluate_update_admission over fixtures
// (no stamp / no disk / no receipt). First matching layer wins.
func PlanUpdateAdmission(
	commitBuild bool,
	imagePresent bool,
	imageValid bool,
	imageErr string,
	imageManager string,
	steward string,
	termuxSource bool,
	detectMethod string,
) *UpdateRefusal {
	if commitBuild {
		r := CommitBuildRefuse()
		return &r
	}
	if imagePresent {
		if !imageValid {
			r := ImageMarkerInvalidRefuse(imageErr)
			return &r
		}
		r := ImageMarkerRefuse(imageManager)
		return &r
	}
	if steward == "" && termuxSource {
		r := SourceOnTermuxRefuse()
		return &r
	}
	if steward != "" && steward != "unknown" {
		r := StewardRefuse(steward)
		return &r
	}
	return DetectMethodRefuse(detectMethod)
}
