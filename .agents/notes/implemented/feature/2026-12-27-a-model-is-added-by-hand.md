# Agent Note: A model is added by hand

Status: implemented

## Problem

A provider shows the models it reports. Some services report none or only a part: a gateway without a list, a preview model that only certain accounts may use, a new model an installed program does not know yet. The daemon has long read `additional_models` of a provider from `config.yaml`, but neither the app nor the command line could write them.

## Decision

- **In the app** the list of a provider's models ends with "Add a model" and a field for its ID. A model added there has a button that removes it; the models the provider reports have none. The list also shows when it is empty, since that is when somebody needs it.
- **On the command line** `kaji provider add-model <provider> <model>` and `remove-model` do the same, with `--name` for a name to show.
- Where somebody chose which models the pickers show, an added one is among them.
- **Kaji's own agent describes a model by its name**, so an added one has thinking levels and, where the name is known, the size of its context, like the listed ones.
- A model added by hand that the provider starts to report later takes the name the provider gives it.

## Alternatives considered

- **Any text accepted as a model in the picker**: a typing error would then only show in the first turn.
- **Asking the service whether it knows the model**: that costs a request that is paid for. `kaji provider verify <provider>/<model>` does it on demand.

## Consequences

- Providers that say their list is complete, and NSGo Bots, which have one model, do not offer it.
- It works with older daemons, which already read these models.

## Verification required

`TestCLIAddsAnotherModelService` adds and removes a model on the command line, `TestKajiAgentSetup` in the app.
