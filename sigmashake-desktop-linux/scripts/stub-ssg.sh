#!/bin/sh
case "${1:-}" in
  --version | version)
    echo "ssg 0.0.0-stub"
    ;;
  daemon | serve)
    trap 'exit 0' TERM INT
    while :; do sleep 1; done
    ;;
esac
exit 0
