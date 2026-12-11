/**
 * The GoFlow release these docs describe. Every part of a release (Go module,
 * server, console, CLI, @nuulab/goflow, @nuulab/workflow-kit) shares it.
 * pkg/version's TestVersionsAgree fails if this drifts from pkg/version.Release.
 */
export const GOFLOW_VERSION = '0.4.0';

/** Whether GOFLOW_VERSION is tagged yet. Flip to true when the release is cut. */
export const GOFLOW_VERSION_RELEASED = true;
