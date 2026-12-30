#!/bin/bash
for client in pilot inbox ade studio arena automation canvas chat coordinator flow ops review; do
  free=$(df -g "$HOME" | awk 'NR==2{print $4}')
  [ "$free" -ge 8 ] || { echo "$client: stopped, $free GB free"; exit 1; }
  start=$(date +%s)
  mise exec go@1.27.5 -- make build CLIENT=apps/$client > /tmp/accept-$client.log 2>&1
  code=$?
  echo "$client: exit $code in $(( $(date +%s) - start ))s, $free GB were free"
  [ $code = 0 ] || tail -5 /tmp/accept-$client.log
done
