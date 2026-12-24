#compdef vmgen
# zsh completion for vmgen (vmgen completion zsh). vmgen itself says what fits: vmgen _complete WORD...
_vmgen() {
    local answer line tab=$'\t'
    local -a before found
    (( CURRENT > 2 )) && before=("${(@Q)words[2,CURRENT-1]}")
    answer=$(command vmgen _complete "${before[@]}" "$PREFIX" 2>/dev/null) || return 1
    case $answer in
        '') return 1 ;;
        :dirs) _files -/; return ;;
        :files) _files; return ;;
    esac
    for line in "${(@f)answer}"; do
        # _describe wants word:description
        found+=("${${line%%$tab*}//:/\\:}:${line#*$tab}")
    done
    _describe -t vmgen vmgen found
}
if [[ ${funcstack[1]} == _vmgen ]]; then
    _vmgen "$@" # loaded from fpath by the first press of TAB
else
    compdef _vmgen vmgen
fi
