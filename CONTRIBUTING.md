# Contributing

Thanks for helping. Claudia has one maintainer, so small, focused pull requests get reviewed fastest. For anything large, such as support for another CLI or a change to how runs work, open an issue first.

To report a vulnerability, don't open an issue. See [SECURITY.md](SECURITY.md).

## Setup

You need Go (the version in `go.mod`) and Docker, plus [golangci-lint](https://golangci-lint.run), Node and ShellCheck for linting. The README's [Development](README.md#development) section shows where things live and the `make` commands.

## Before opening a pull request

- `make test` and `make lint` pass. CI runs both, and `main` only accepts pull requests that pass.
- If you changed how runs, tasks, approvals, containers or the installer behave, run `make e2e` too. It needs Docker and takes about 10 minutes. It uses its own throwaway stack, but won't start while agent containers from a real install exist.
- Commit messages follow [Conventional Commits](https://www.conventionalcommits.org), for example `fix(queue): ...`. Keep one change per commit, so a fix can be reverted on its own.
- Pull requests target `main`.

## Rules worth knowing

- **Agent output is untrusted.** A prompt-injected agent writes it. In the UI, it reaches the page only through `textContent` or `h()` in `web/js/dom.js`, never through `innerHTML`.
- **Secrets stay out of the containers' environment.** Credentials are passed on each `docker exec`, and git tokens only while git runs. Nothing secret goes in `docker run` or in logs.
- **No build step.** The UI is plain JavaScript modules, served as they are.
- **Few dependencies.** Prefer the standard library. A new dependency needs a reason in its pull request.
- **CLI output fixtures are real.** When you change a CLI version in `Dockerfile.agent`, record new fixtures by running that CLI against `test/fakemodel`, and update the versions listed in `internal/adapter/testdata/README.md`.
