/**
 * @nuulab/workflow-kit — headless core of the GoFlow Workflow Kit.
 *
 * No DOM side effects: import it in any framework (or on the server) to build
 * a fully custom UI. For ready-made components import
 * "@nuulab/workflow-kit/elements" (Web Components) or ".../react".
 */
export * from './core/types';
export { validateValue, schemaAt, schemaTypeName, type SchemaError } from './core/schema';
export { parseRefs, singleRef, resolve, lookup, formatValue, refAtCaret, containsRef, type Ref } from './core/templates';
export { OPS, isUnary, opLabel, evaluateCondition, evaluateRule, parseDuration, formatDuration } from './core/conditions';
export { Graph, guaranteed, collectIds, PlanError, type PlanItem } from './core/graph';
export { validate, variables, incomingVariables, hasErrors, nodeOutputSchema, describeCron, validCron, flattenSchema } from './core/validate';
export { computeLayout, edgeKey, NODE_W, NODE_H, type Layout, type Box, type EdgeGeometry, type AddSlot } from './core/layout';
export { EditorStore, emptyDefinition, canonicalJSON, normalize, type EditorState, type Selection, type InsertTarget, type NewNode } from './core/store';
export { KitClient, tokenExpiry, type KitClientOptions } from './core/client';
export { MockAdapter, sharedMock, DEMO_CATALOG, SAMPLE_WORKFLOW, summary, type MockOptions } from './core/mock';
