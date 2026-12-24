# fish completion for vmgen (vmgen completion fish). vmgen itself says what fits: vmgen _complete WORD...
function __vmgen_complete
    set -l words (commandline -opc)
    while string match -q -- '*=*' "$words[1]" # VAR=value before the command
        set -e words[1]
    end
    set -e words[1]
    set -l cur (commandline -ct)
    set -l answer (command vmgen _complete $words "$cur" 2>/dev/null)
    switch "$answer[1]"
        case :dirs
            __fish_complete_directories "$cur"
        case :files
            __fish_complete_path "$cur"
        case '*'
            test (count $answer) -gt 0; and printf '%s\n' $answer
    end
end
complete -c vmgen -f -a '(__vmgen_complete)'
