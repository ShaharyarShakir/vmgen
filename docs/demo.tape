# run by demo.sh
Output demo.gif
Output demo.mp4
Set Shell bash
Set FontFamily "JetBrainsMono Nerd Font"
Set FontSize 18
Set Width 1200
Set Height 720
Set Padding 18
Set Framerate 15
Set TypingSpeed 55ms
Set Theme "Catppuccin Mocha"
Set WindowBar Colorful
Hide
Type "cd ~/vmgen-demo/shop && export PS1='\[\e[36m\]\W\[\e[0m\] $ ' && clear" Enter
Sleep 1s
Show
Type "ls" Enter
Sleep 1s
Type "vmgen up" Enter
Sleep 4s
Enter
Sleep 8s
Type "node --version && hostname" Enter
Sleep 2s
Type "nohup npm run dev >/dev/null 2>&1 &" Enter
Sleep 2500ms
Type "exit" Enter
Sleep 2s
Type "curl localhost:3000   # from this computer" Enter
Sleep 3s
Type "vmgen ls" Enter
Sleep 3s
Type "vmgen" Enter
Sleep 3s
Tab
Sleep 1500ms
Tab
Sleep 1s
Tab
Sleep 3s
Type "q"
Sleep 1s
