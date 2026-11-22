# ~/.zshrc - vmgen's fast zsh setup
#
# No plugin manager and no network access: a new shell only sources files that
# are already installed, so it starts quickly even in a fresh VM. Starship
# provides the prompt; the native fallback below keeps something nice when the
# distro has no Starship package.

# Interactive shells only
[[ $- == *i* ]] || return 0

# ---------- Environment ----------
export EDITOR=nvim VISUAL=nvim YAZI_EDITOR=nvim
export _ZO_ECHO=1
typeset -U path fpath
path=("/usr/local/bin" "$HOME/.local/bin" "$HOME/.npm-global/bin" $path)
export PATH

# ---------- History ----------
HISTFILE=$HOME/.zsh_history
HISTSIZE=20000
SAVEHIST=20000
setopt append_history share_history hist_ignore_all_dups hist_ignore_space \
       hist_save_no_dups hist_find_no_dups extended_history

# ---------- Keys ----------
bindkey -e
bindkey '^p' history-search-backward
bindkey '^n' history-search-forward

# ---------- Completion ----------
# compinit's dump is reused for a day; doing the full scan on every shell is
# one of the biggest startup costs in a zsh configuration. zsh/datetime and
# zsh/stat are built in, so checking the cache spawns no processes at all.
zmodload zsh/datetime zsh/stat 2>/dev/null
autoload -Uz compinit
zcompdump=${XDG_CACHE_HOME:-$HOME/.cache}/zsh/zcompdump
mkdir -p "${zcompdump:h}" 2>/dev/null
zstat -A _zcd_mtime +mtime -- "$zcompdump" 2>/dev/null || _zcd_mtime=0
if [[ -s $zcompdump && $(( EPOCHSECONDS - _zcd_mtime )) -lt 86400 ]]; then
  compinit -C -d "$zcompdump"
else
  compinit -d "$zcompdump"
fi
unset _zcd_mtime

zstyle ':completion:*' matcher-list 'm:{a-zA-Z}={A-Za-z}'
zstyle ':completion:*' list-colors "${(s.:.)LS_COLORS}"
zstyle ':completion:*' menu no
zstyle ':completion:*:descriptions' format '%F{yellow}%d%f'

# ---------- Optional distro plugins ----------
# These are installed when the distro has them (see lib/dotfiles.sh). Loading
# them from fixed paths avoids cloning anything at shell startup.
for _f in \
  /usr/share/zsh-autosuggestions/zsh-autosuggestions.zsh \
  /usr/share/zsh/plugins/zsh-autosuggestions/zsh-autosuggestions.zsh; do
  [[ -r $_f ]] && { source "$_f"; break }
done
unset _f 2>/dev/null

if (( $+commands[fzf] )); then
  if _fzf=$(fzf --zsh 2>/dev/null); then
    eval "$_fzf"
  else
    for _f in \
      /usr/share/fzf/shell/key-bindings.zsh \
      /usr/share/fzf/key-bindings.zsh \
      /usr/share/doc/fzf/examples/key-bindings.zsh; do
      [[ -r $_f ]] && { source "$_f"; break }
    done
    unset _f 2>/dev/null
  fi
  unset _fzf 2>/dev/null
fi

# Syntax highlighting wraps widgets, so it goes after the integrations above.
for _f in \
  /usr/share/zsh-syntax-highlighting/zsh-syntax-highlighting.zsh \
  /usr/share/zsh/plugins/zsh-syntax-highlighting/zsh-syntax-highlighting.zsh; do
  [[ -r $_f ]] && { source "$_f"; break }
done
unset _f 2>/dev/null

(( $+commands[zoxide] )) && eval "$(zoxide init zsh)"

# ---------- Aliases ----------
alias v=nvim vi=nvim c=clear cls=clear lg=lazygit t=task tl='task --list-all'
alias ..='cd ..' ...='cd ../..' ....='cd ../../..' he='cd ~' bd='cd "$OLDPWD"'

if (( $+commands[eza] )); then
  alias ls='eza --icons -lah --group-directories-first --git'
  alias ll='eza -lh --icons' la='eza -la --icons' lt='eza -T --icons'
else
  alias ls='ls -aFh --color=auto' ll='ls -lh' la='ls -Alh'
fi
(( $+commands[rg] )) && alias grep=rg

mkdirg() { mkdir -p "$1" && cd "$1" }

# yazi: cd to the last directory on exit
y() {
  local tmp cwd
  tmp=$(mktemp -t yazi-cwd.XXXXXX) || return
  command yazi "$@" --cwd-file="$tmp"
  cwd=$(<"$tmp")
  [[ -n $cwd && $cwd != $PWD && -d $cwd ]] && builtin cd -- "$cwd"
  rm -f -- "$tmp"
}

# ---------- Prompt ----------
if (( $+commands[starship] )); then
  export STARSHIP_CONFIG=${STARSHIP_CONFIG:-$HOME/.config/starship.toml}
  eval "$(starship init zsh)"
else
  # Native fallback: still two lines, colors and the current directory, but no
  # process spawns and no git calls on every prompt.
  PROMPT='%F{green}╭─%f%F{cyan}%n@%m%f %F{blue}%~%f
%F{green}╰─%f%F{green}❯%f '
fi

 export TERM=xterm-256color
