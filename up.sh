gitpush "up"
./scripts/build.sh
./scripts/package-desktop.sh
rm -rf /Applications/MPlay.app
mv /Users/51pwn/MyWork/mplay/dist/MPlay.app /Applications/

