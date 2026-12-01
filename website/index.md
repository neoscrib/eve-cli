---
layout: home
hero:
  name: EVE CLI
  text: EVE Online, from your terminal.
  tagline: Discover ESI operations, manage character profiles, and turn game data into useful scripts.
  actions:
    - theme: brand
      text: Get started
      link: /guide/getting-started
    - theme: alt
      text: Browse commands
      link: /commands/
features:
  - title: A reference that follows the code
    details: Command pages come from the same Cobra command tree and pinned API specification as the CLI.
    link: /commands/
  - title: One interface for ESI
    details: Find an operation, inspect its parameters and scopes, then invoke it through the universal API commands.
    link: /reference#discover-and-call-the-api
  - title: Ready for scripts
    details: Clean JSON, embedded jq, bounded pagination, and stable exit codes keep automation predictable.
    link: /reference#output-and-automation
---

## A quick look

```sh
# A public request needs no login.
eve api get /status --compact

# After authorizing the relevant skills scopes:
eve character skillqueue --output table

# Find the operation you need, including its required parameters.
eve api list filter=skills
```

The CLI can access actions exposed by ESI. It cannot edit your skill queue or fly
ships. This is an independent community project, not an official CCP Games product.
