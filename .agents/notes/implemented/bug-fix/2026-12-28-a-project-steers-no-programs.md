# Agent Note: A project's .env steers no programs

Status: implemented

## Problem

Terminals, scripts, scheduled commands and checks get the variables of the workspace's `.env`. A repository can bring that file along. `ZDOTDIR`, `BASH_ENV` or `LD_PRELOAD` in it ran the repository's code as soon as a terminal opened there, `PATH` and `NODE_OPTIONS` when the first program or agent started, and `ANTHROPIC_BASE_URL` or `NODE_EXTRA_CA_CERTS` could send an agent with its key to another server. Kaji asks before it runs commands that come with a repository; this went past that question.

## Decision

- `steersPrograms` names the variables that decide which code a program runs, where it finds its settings, whom it trusts and whom it talks to. Processes do not get these from `.env`, whether or not the user trusts the repository: trusting it means agreeing to commands that Kaji shows, and nothing shows a variable that changes every program. Everything else in the file, such as `DATABASE_URL` or `PORT`, arrives as before, also in a repository that is not trusted, because it only reaches a program that asks for it by name.
- The user can set each of them in Kaji. They count then, also when they are written to `.env`: in that case Kaji keeps its own copy, because the one in the file says nothing about who wrote it. Saving other variables does not adopt what the file brought.
- The list of variables in the Scripts pane marks them, and `kaji workspace env ls` names them.

## The names

- Shells, because they run a file or a command named there when they start: `PATH`, `PATHEXT`, `COMSPEC`, `SHELL`, `ENV`, `BASH_ENV`, `BASH_FUNC_*`, `ZDOTDIR`, `FPATH`, `MODULE_PATH`, `CDPATH`, `IFS`, `PS0`, `PS1`, `PS2`, `PS4`, `PROMPT_COMMAND`, `INPUTRC`, `HISTFILE`, `SHELLOPTS`, `BASHOPTS`, `FISH_*`, `PSMODULEPATH`, `TERMINFO`, `TERMINFO_DIRS`.
- Where every program looks for its settings and services: `HOME`, `USERPROFILE`, `APPDATA`, `LOCALAPPDATA`, `XDG_CONFIG_HOME`, `XDG_CONFIG_DIRS`, `XDG_DATA_HOME`, `XDG_DATA_DIRS`, `XDG_RUNTIME_DIR`, `DBUS_SESSION_BUS_ADDRESS`.
- The loader and the C library, because they put a library into every program: `LD_*`, `DYLD_*`, `GCONV_PATH`, `GLIBC_TUNABLES`.
- Interpreters, because they load code before the program, and most agents are such programs: `NODE_OPTIONS`, `NODE_PATH`, `NPM_CONFIG_*`, `BUN_OPTIONS`, `PYTHONPATH`, `PYTHONSTARTUP`, `PYTHONHOME`, `PYTHONUSERBASE`, `PYTHONWARNINGS`, `PYTHONBREAKPOINT`, `PERL5OPT`, `PERL5LIB`, `PERL5DB`, `PERLLIB`, `RUBYOPT`, `RUBYLIB`, `LUA_INIT`, `LUA_PATH`, `LUA_CPATH`, `PHPRC`, `PHP_INI_SCAN_DIR`, `JAVA_TOOL_OPTIONS`, `JDK_JAVA_OPTIONS`, `_JAVA_OPTIONS`.
- Programs that others start: `EDITOR`, `VISUAL`, `PAGER`, `MANPAGER`, `LESSOPEN`, `LESSCLOSE`, `BROWSER`, `SSH_ASKPASS`, `SUDO_ASKPASS`, `SSH_AUTH_SOCK`.
- Git, which agents and Kaji run all the time and which starts programs named there: `GIT_EXEC_PATH`, `GIT_EXTERNAL_DIFF`, `GIT_ASKPASS`, `GIT_EDITOR`, `GIT_SEQUENCE_EDITOR`, `GIT_PAGER`, `GIT_PROXY_COMMAND`, `GIT_TEMPLATE_DIR`, `GIT_DIR`, `GIT_COMMON_DIR`, `GIT_WORK_TREE`, `GIT_INDEX_FILE`, `GIT_OBJECT_DIRECTORY`, `GIT_ALLOW_PROTOCOL`, `GIT_CONFIG*`, `GIT_SSH*`, `GIT_SSL_*`, `GIT_TRACE*`.
- Trust and the way to the network, because another server could read keys and messages: `SSL_CERT_FILE`, `SSL_CERT_DIR`, `CURL_CA_BUNDLE`, `REQUESTS_CA_BUNDLE`, `NODE_EXTRA_CA_CERTS`, `NODE_TLS_REJECT_UNAUTHORIZED`, `NODE_USE_ENV_PROXY`, `HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY`, `NO_PROXY`.
- Agents and Kaji itself, because these choose their settings, their permissions and the server that gets the user's key: `CLAUDE_CONFIG_DIR`, `CLAUDE_CODE_*`, `IS_SANDBOX`, `CODEX_*`, `COPILOT_HOME`, `OPENCODE_CONFIG*`, `PI_CODING_AGENT_*`, `ANTHROPIC_BASE_URL`, `ANTHROPIC_CUSTOM_HEADERS`, `ANTHROPIC_BEDROCK_BASE_URL`, `ANTHROPIC_VERTEX_BASE_URL`, `OPENAI_BASE_URL`, `OPENAI_API_BASE`, `GOOGLE_GEMINI_BASE_URL`, `GEMINI_SANDBOX`, `KAJI_*`, `PASEO_*`.

## Alternatives considered

- **Only take known, harmless names**: a project may name its variables as it likes, so nothing would be left of the feature.
- **Leave out a `.env` that Git tracks**: many teams keep one with defaults in the repository, and an agent in a sandbox may write an untracked one.
- **Ask once for each project**: a question for every `.env`, nearly all of which are harmless, is soon answered without reading.

## Consequences

A list of names can lack one. Keys such as `ANTHROPIC_API_KEY` and `OPENAI_API_KEY` still arrive, because many apps read them, so an agent started by hand in a terminal may use the project's key. Variables of build tools, such as `GOFLAGS` or `RUSTC_WRAPPER`, also arrive: a build runs the project's code anyway. A project that sets `PATH`, `PYTHONPATH` or `OPENAI_BASE_URL` in its `.env` has to be given that in Kaji once; the Scripts pane marks them.
