### Command line

- `kaji logs`, `kaji status`, `kaji daemon config` and all other commands that print text end with an error when their output cannot be written, for example because the disk is full, and `kaji logs -f` stops then.
