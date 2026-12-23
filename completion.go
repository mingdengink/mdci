package main

import "slices"

// Only complete arguments. Never inspect a repository or dispatch a build.
func completions(prev []string) []string {
	if len(prev) > 0 && prev[0] == "completion" {
		if len(prev) == 1 {
			return []string{"powershell", "bash", "zsh", "fish"}
		}
		return nil
	}
	var result []string
	for _, name := range projects {
		if _, _, err := parse(append(slices.Clone(prev), name), func() string { return "" }); err == nil {
			result = append(result, name)
		}
	}
	if len(prev) == 0 {
		result = append(result, "completion")
	}
	if !slices.Contains(prev, "-v") && !slices.Contains(prev, "-w") && !slices.Contains(prev, "--watch") {
		result = append(result, "-v", "-w", "--watch")
	}
	return append(result, "-h", "--help")
}

var shellScripts = map[string]string{
	"powershell": `Register-ArgumentCompleter -Native -CommandName mdci,mdci.exe -ScriptBlock {
    param($wordToComplete, $commandAst, $cursorPosition)
    $previous = @($commandAst.CommandElements | Select-Object -Skip 1 | ForEach-Object {
        if ($_.Extent.EndOffset -lt $cursorPosition) { $_.Extent.Text }
    })
    mdci __complete @previous | ForEach-Object {
        if ($_.StartsWith($wordToComplete, [StringComparison]::OrdinalIgnoreCase)) {
            [System.Management.Automation.CompletionResult]::new($_, $_, 'ParameterValue', $_)
        }
    }
}`,
	"bash": `_mdci_complete() {
    local word
    COMPREPLY=()
    while IFS= read -r word; do
        [[ $word == "${COMP_WORDS[COMP_CWORD]}"* ]] && COMPREPLY+=("$word")
    done < <(mdci __complete "${COMP_WORDS[@]:1:COMP_CWORD-1}")
    return 0
}
complete -F _mdci_complete mdci`,
	"zsh": `_mdci_complete() {
    local -a previous candidates
    if (( CURRENT > 2 )); then previous=("${words[@]:1:CURRENT-2}"); fi
    candidates=("${(@f)$(mdci __complete "${previous[@]}")}")
    compadd -- "${candidates[@]}"
}
compdef _mdci_complete mdci`,
	"fish": `complete -c mdci -f -a '(mdci __complete (commandline -opc)[2..-1])'`,
}
