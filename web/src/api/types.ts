import type { components } from "./schema";

type S = components["schemas"];
export type Provider = S["Provider"];
export type ProviderInput = S["ProviderInput"];
export type ProviderKind = S["ProviderKind"];
export type Refresh = S["Refresh"];
export type ProviderGroup = S["ProviderGroup"];
export type Stream = S["Stream"];
export type Channel = S["Channel"];
export type ChannelStream = S["ChannelStream"];
export type ChannelInput = S["ChannelInput"];
export type ChannelGroup = S["ChannelGroup"];
export type BulkAction = S["BulkAction"];
export type SyncRule = S["SyncRule"];
export type SyncRuleInput = S["SyncRuleInput"];
export type RulePreview = S["RulePreview"];
export type SearchResult = S["SearchResult"];
