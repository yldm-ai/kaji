### Remote desktop and simulators

- Devices paired from the Pair Device dialog or `kaji daemon pair` now receive Owner permissions by default so phones and secondary computers can enable and control remote desktop and Android simulators on cloud and Linux hosts (`--preset` remains available for scoped Operator or Viewer invites).
- Kaji cloud nodes now enable remote desktop by default so Tinydroid works out of the box, while preserving your choice if you switch it off later.
- Permission errors in Remote Desktop and Simulators now explain what is needed in plain language instead of showing raw internal permission names, and repeated identical error notifications replace each other instead of stacking duplicate cards.
