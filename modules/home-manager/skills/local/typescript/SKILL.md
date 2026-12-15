---
name: typescript
description: TypeScript style for building objects, organizing modules, and writing clear functions and traversals. Use when writing, refactoring, or reviewing TypeScript code.
---

# TypeScript

## Build objects with optional fields

Create a typed local variable, then add each optional field with a plain `if`.
This keeps each condition next to the field it controls.

Avoid:

```ts
return {
  ...node,
  width,
  height,
  ...(node.children && { children: layoutChildren(node.children) }),
  ...(node.ports && { ports: placePorts(node.ports, size) }),
};
```

Prefer:

```ts
const placed: Node = { ...node, width, height };
if (node.children) placed.children = layoutChildren(node.children);
if (node.ports) placed.ports = placePorts(node.ports, size);
return placed;
```

Use `{ ...source, key: value }` when you copy an object and replace a few fields.
A spread is the clearest form for that.

If the input has no value for a key, leave the key out instead of setting it to
`undefined`. Add a short comment if the code depends on that difference.

Change local variables, not parameters or their properties. Follow the
repository's lint rules, such as `no-param-reassign`.

## Organize modules

Split a file when it handles several separate concerns, such as placement and
routing in a layout engine. Create a folder named after the original module:

- `index.ts` is the entry point. It contains the module overview, shared
  constants, and the public function that connects the parts. If nothing connects
  them, it re-exports the public functions.
- Each concern gets its own file, named after what it contains.
- Shared types live next to the code that creates them. Import them with
  `import type`.

Export only what the entry point or neighboring files use. Update imports and
tests to use the folder path, then delete the old file. Move the code without
changing it, so that reviewers can see that behavior stays the same. If you also need
to refactor the code, do that in a separate commit.

## Keep functions easy to follow

Avoid deep nesting. Move a nested loop, closure, or condition into a small named
function with early returns. The main function should read like a list of steps.

Create a function only when its name tells the reader more than its body does. If
a wrapper only calls another function and returns a field, inline it.

Avoid:

```ts
function build(root: FillTask): Container {
  depthFirstPreOrder(root, fill);
  return root.target;
}

const copied = build({ source, target });
```

Prefer:

```ts
const root: FillTask = { source, target };
depthFirstPreOrder(root, fill);
const copied = root.target;
```

## Write traversals as loops

Use a loop with an explicit stack or queue to walk trees and graphs. Do not write
recursive functions, including functions that call each other or recurse through a
callback or returned closure. When you change code that uses recursion, convert it
to a loop.

Keep the original visit order. For example, a depth-first pre-order traversal
with a stack must push children in reverse so that it visits the leftmost child
first.

Use the algorithm's common name in the function name and its comment, such as
`depthFirstPreOrder`, `depthFirstPostOrder`, `breadthFirst`, `topologicalOrder`,
`dijkstra`, or `aStar`. When you change a function with a vague name such as
`walk`, `visit`, `run`, or `search`, rename it. If the traversal is part of a public
function such as `layout`, keep that name and mention the algorithm in the comment.

Keep one copy of each traversal helper. If the module already has one under
another name, rename it and update its callers instead of adding a second.
