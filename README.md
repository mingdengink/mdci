# mdci

Command-line tool for Mingdeng releases.

## Install

```sh
go install github.com/mingdengink/mdci@latest
```

## Tab completion

Add the matching line to your shell profile.

| Shell | Command |
| --- | --- |
| PowerShell | `mdci completion powershell \| Out-String \| Invoke-Expression` |
| Bash | `source <(mdci completion bash)` |
| Zsh (after compinit) | `source <(mdci completion zsh)` |
| Fish | `mdci completion fish \| source` |
