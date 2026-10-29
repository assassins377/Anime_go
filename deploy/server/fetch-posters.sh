#!/usr/bin/env bash
# Скачивает постеры с AniList (по idMal) и конвертирует в webp шириной 480 (пропорции сохраняются, кадрирование — object-fit в CSS). Только тестовый сервер.
set -u
OUT=/opt/anime_go/media/posters; mkdir -p "$OUT"; T=$(mktemp -d)
while read -r slug mal year; do
  q="{\"query\":\"{Media(idMal:$mal,type:ANIME){title{romaji english} seasonYear startDate{year} episodes format coverImage{extraLarge}}}\"}"
  r=$(curl -s -m 30 -X POST -H "Content-Type: application/json" -d "$q" https://graphql.anilist.co)
  url=$(jq -r '.data.Media.coverImage.extraLarge // empty' <<<"$r")
  info=$(jq -r '.data.Media | "\(.title.english // .title.romaji) | \(.startDate.year) | \(.format) | \(.episodes)"' <<<"$r")
  y=$(jq -r '.data.Media.startDate.year' <<<"$r")
  if [ -z "$url" ] || [ "$y" != "$year" ]; then echo "MISS $slug ($info)"; sleep 1; continue; fi
  if curl -s -m 60 -o "$T/$slug" "$url" && cwebp -quiet -q 80 -resize 480 0 "$T/$slug" -o "$OUT/$slug.webp" 2>/dev/null; then
    echo "OK   $slug | $info | $(du -k "$OUT/$slug.webp" | cut -f1)K"
  else echo "FAIL $slug ($info)"; fi
  sleep 1
done <<'L'
fullmetal-alchemist-brotherhood 5114 2009
steins-gate 9253 2011
cowboy-bebop 1 1998
death-note 1535 2006
neon-genesis-evangelion 30 1995
spirited-away 199 2001
mushishi 457 2005
hellsing-ultimate 777 2006
hunter-x-hunter-2011 11061 2011
attack-on-titan 16498 2013
one-punch-man 30276 2015
mob-psycho-100 32182 2016
your-name 32281 2016
a-silent-voice 28851 2016
made-in-abyss 34599 2017
violet-evergarden 33352 2018
devilman-crybaby 35120 2018
haikyuu 20583 2014
kaguya-sama 37999 2019
demon-slayer 38000 2019
jujutsu-kaisen 40748 2020
spy-x-family 50265 2022
cyberpunk-edgerunners 42310 2022
frieren 52991 2023
one-punch-man-season-2 34134 2019
mob-psycho-100-ii 37510 2019
demon-slayer-mugen-train 40456 2020
jujutsu-kaisen-0 48561 2021
frieren-season-2 59978 2026
frieren-season-3 63816 2027
L
rm -rf "$T"; chmod -R a+rX /opt/anime_go/media
