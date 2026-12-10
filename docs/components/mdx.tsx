import defaultMdxComponents from 'fumadocs-ui/mdx';
import { Accordion, Accordions } from 'fumadocs-ui/components/accordion';
import { File, Files, Folder } from 'fumadocs-ui/components/files';
import { ImageZoom } from 'fumadocs-ui/components/image-zoom';
import { Step, Steps } from 'fumadocs-ui/components/steps';
import { Tab, Tabs } from 'fumadocs-ui/components/tabs';
import { TypeTable } from 'fumadocs-ui/components/type-table';
import type { MDXComponents } from 'mdx/types';
import { Badge, Feature, FeatureGrid, PlaygroundGrid } from './mdx/blocks';
import { Mermaid } from './mdx/mermaid';
import { FactoryConfigurator } from './playbook/configurator';
import { PlaybookProgress, PlaybookStage, StageField, StagePackages } from './playbook/stage';
import { AgentBuilder } from './playground/agent-builder';
import { ApiExplorer, ApiPlayground } from './playground/api-playground';
import { ChatPlayground } from './playground/chat-playground';
import { CronPlayground } from './playground/cron-playground';
import { GatewaySimulator } from './playground/gateway-simulator';
import { SdkPlayground } from './playground/sdk-playground';
import { WorkflowBuilder } from './playground/workflow-builder';
import { WorkflowKitPlayground } from './playground/workflow-kit-playground';

// Keep in sync with the allow-list in scripts/check-mdx.mjs.
export function getMDXComponents(components?: MDXComponents) {
  return {
    ...defaultMdxComponents,
    Accordion,
    Accordions,
    File,
    Files,
    Folder,
    ImageZoom,
    Step,
    Steps,
    Tab,
    Tabs,
    TypeTable,
    Mermaid,
    Badge,
    Feature,
    FeatureGrid,
    PlaygroundGrid,
    ApiPlayground,
    ApiExplorer,
    ChatPlayground,
    AgentBuilder,
    WorkflowBuilder,
    GatewaySimulator,
    SdkPlayground,
    CronPlayground,
    WorkflowKitPlayground,
    FactoryConfigurator,
    PlaybookProgress,
    PlaybookStage,
    StageField,
    StagePackages,
    ...components,
  } satisfies MDXComponents;
}

export const useMDXComponents = getMDXComponents;

declare global {
  type MDXProvidedComponents = ReturnType<typeof getMDXComponents>;
}
