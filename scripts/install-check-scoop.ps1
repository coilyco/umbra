iex "& {$(irm get.scoop.sh)} -RunAsAdmin"
$env:PATH = "$HOME\scoop\shims;$env:PATH"
scoop bucket add coilyco https://github.com/coilyco/scoop-bucket
scoop install coilyco/umbra
umbra --version
