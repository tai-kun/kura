## Commit Messages

Use Conventional Commits (`<type>(<scope>): <subject>`) and write all commit messages in **Japanese**.

- **Types**: `feat`, `fix`, `docs`, `refactor`, `style`, `test`, `perf`, `chore` (`<scope>` is optional).
- **Subject**: Concise summary in Japanese (~30 chars max), no trailing `。` or `.`.
- **Body** (optional): Separate from the subject with a blank line; explain *why*, not *how*.
- **Footer** (optional): Issue references (`Fixes #123`) or `BREAKING CHANGE: ...`.
- **Granularity**: One logical change per commit.

```text
fix(checkout): クーポン適用時に消費税が二重計算される不具合を修正

割引前の金額に税率を掛けていたため、割引後に算出するよう計算順序を変更します。

Fixes #412
```

## Comments

### Basic Policy

In principle, **comments should not be left in the code**. Express _what_ the code does through the code itself—using clear variable names, descriptive function names, and proper function decomposition.
Comments are permitted **only when they fall into one of the following five categories**.

### Permitted Comment Categories

| Category                              | Description                                                                                                                            | Example                                                                                                                            |
| :------------------------------------ | :------------------------------------------------------------------------------------------------------------------------------------- | :--------------------------------------------------------------------------------------------------------------------------------- |
| **1. External Behavior Explanations** | Clarifications of non-obvious (counterintuitive) behavior caused by immutable third-party libraries or platform specifications.        | `// Delay scrolling by 100ms to work around a Safari rendering bug.`                                                               |
| **2. Tool Directives (Ignore Rules)** | Directives that intentionally suppress warnings or errors from linters, formatters, or TypeScript (including a reason is recommended). | `// oxlint-disable-next-line no-console`<br>`// @ts-expect-error Work around incomplete type definitions in the external library.` |
| **3. Public API Specifications**      | Doc comments defining the contract (parameters, return values, exceptions, etc.) of functions, classes, or modules exposed externally. | `/** Retrieves profile information for a given user ID. */`                                                                        |
| **4. Design & Context Links**         | Reference links to issues or RFCs that explain constraints or historical context that cannot be expressed in code alone.               | `// See RFC-0012 for details on specification constraints: https://example.com/rfc/0012`                                           |
| **5. Test Structuring**               | Comments indicating the sections of the AAA (Arrange-Act-Assert) pattern in test code.                                                 | `// Arrange`<br>`// Act`<br>`// Assert`                                                                                            |

### Key Guidelines

- **Do not write _what_ is already obvious from reading the code**
  - Remove summary comments or step-by-step explanations of logic, and instead resolve them by improving code readability through refactoring.
- **Limit comments to the _why_ (context not evident from the code) or tool directives**
  - Categories 1–4 share background context on _why_ an implementation is necessary or provide instructions to tooling, while Category 5 is an exception made to preserve readability in tests.

## ui-sdk

Before using `ui-sdk`, follow any instructions provided by the `ui-sdk` skill (if installed) and read `node_modules/@ui-sdk/react/docs/llms.txt`. To build new components, locate the relevant section in `node_modules/@ui-sdk/react/docs/core.md` and refer to the corresponding `rendering.md` file.
