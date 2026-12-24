# bash completion for vmgen (vmgen completion bash). vmgen itself says what fits: vmgen _complete WORD...
_vmgen() {
    local IFS=$' \t\n' line=${COMP_LINE:0:COMP_POINT} cur answer candidate cut
    local -a words
    COMPREPLY=()
    # not COMP_WORDS: bash also splits those at ":" and "@", which are part of tool names
    read -r -a words <<<"$line"
    while [[ ${words[0]-} == *=* ]]; do words=("${words[@]:1}"); done # VAR=value before the command
    [[ $line == *[[:space:]] ]] && words+=("")
    [[ ${#words[@]} -gt 1 ]] || return 0
    cur=${words[${#words[@]}-1]}
    answer=$(command vmgen _complete "${words[@]:1}" 2>/dev/null) || return 0
    case $answer in
        "") return 0 ;;
        :dirs) compopt -o dirnames; return 0 ;;
        :files) compopt -o default; return 0 ;;
    esac
    # bash replaces only what follows the last break character of the word
    cut=${cur%"${cur##*["$COMP_WORDBREAKS"]}"}
    while IFS= read -r candidate; do
        candidate=${candidate%%$'\t'*}
        COMPREPLY+=("${candidate#"$cut"}")
    done <<<"$answer"
}
complete -F _vmgen vmgen
