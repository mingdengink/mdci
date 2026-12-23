# mdci

Command-line tool for Mingdeng releases.

## Install

```sh
go install github.com/mingdengink/mdci@latest
```

## Kaoyan releases

Run `mdci kserver kmanager -v` to tag the current main commits in `kaoyan_server` and `kaoyan_manager` and follow both releases through the shared build workflow. The CLI checks the deploy job before reporting success. These targets use Task and never trigger Tutor installer builds.

## Tab completion

Add the matching line to your shell profile.

| Shell | Command |
| --- | --- |
| PowerShell | `mdci completion powershell \| Out-String \| Invoke-Expression` |
| Bash | `source <(mdci completion bash)` |
| Zsh (after compinit) | `source <(mdci completion zsh)` |
| Fish | `mdci completion fish \| source` |
