export type AdminIdentity = {
  user_id: string;
  email?: string;
  roles: string[];
  permissions: string[];
};

export type PageMeta = {
  page: number;
  per_page: number;
  total: number;
};

export type BusinessCounts = {
  total: number;
  claimed: number;
  unclaimed: number;
  added_today: number;
};

export type ClaimCounts = {
  pending: number;
  approved: number;
  rejected: number;
  revoked: number;
};

export type ConflictCounts = {
  open: number;
  resolved_last_7d: number;
};

export type SourceCount = { source: string; count: number };
export type StatusCount = { status: string; count: number };

export type WorkerView = {
  worker_id: string;
  mode: string;
  online: boolean;
  env_enabled: boolean;
  daily_budget: number;
  current_run_id?: string | null;
  current_item: string;
  last_seen?: string | null;
  note: string;
};

export type CrawlerSource = {
  source: string;
  display_name: string;
  kind: string;
  trust_rank: number;
  enabled: boolean;
  supports_retry: boolean;
  supports_reindex: boolean;
  desired_state: string;
  control_version: number;
  control_note: string;
  control_updated_by: string;
  control_updated_at: string;
  worker?: WorkerView | null;
  today_http_requests: number;
  daily_budget: number;
};

export type Overview = {
  businesses: BusinessCounts;
  claims: ClaimCounts;
  conflicts: ConflictCounts;
  by_source: SourceCount[];
  by_operational_status: StatusCount[];
  sources: CrawlerSource[];
};

export type CompanyListItem = {
  id: string;
  registered_name: string;
  trade_name?: string | null;
  tin: string;
  data_source: string;
  operational_status: string;
  claimed: boolean;
  pending_claim: boolean;
  open_conflicts: number;
  updated_at: string;
};

export type Company = {
  id: string;
  tin: string;
  registered_name: string;
  trade_name?: string | null;
  registered_name_am?: string | null;
  business_type: string;
  operational_status: string;
  registration_date?: string | null;
  address: string;
  contact_phone?: string | null;
  contact_email?: string | null;
  website?: string | null;
  data_source: string;
  source_synced_at?: string | null;
  created_at: string;
  updated_at: string;
  deleted_at?: string | null;
  merged_into?: string | null;
  claimed: boolean;
  pending_claim: boolean;
};

export type CompanyClaim = {
  id: string;
  requester_user_id: string;
  status: string;
  requested_at: string;
  reviewed_at?: string | null;
  reviewed_by_user_id?: string | null;
  rejection_reason?: string | null;
};

export type CompanyConflict = {
  id: number;
  field: string;
  candidate_value?: unknown;
  candidate_source: string;
  chosen_value?: unknown;
  chosen_source: string;
  rule?: string | null;
  status: string;
  created_at?: string | null;
  resolved_at?: string | null;
};

export type CompanySource = {
  source: string;
  display_name: string;
  trust_rank: number;
  status: string;
  link_method: string;
  confidence?: number | null;
  last_synced_at?: string | null;
};

export type CompanyCategory = {
  source: string;
  sector_slug: string;
  sector_id?: string;
  sector_label: string;
  category_slug: string;
  category_label: string;
};

export type CompanyAttribute = {
  source: string;
  key: string;
  label: string;
  value: string;
  raw: Record<string, unknown>;
  source_record_id?: number;
};

export type CompanyDetail = {
  business: Company;
  sources: CompanySource[];
  claims: CompanyClaim[];
  conflicts: CompanyConflict[];
  phones: { number: string; kind?: string | null; source: string; is_primary: boolean }[];
  categories: CompanyCategory[];
  attributes: CompanyAttribute[];
  licenses: {
    id: string;
    license_number?: string | null;
    trade_name?: string | null;
    status?: number | null;
    status_description?: string | null;
    region?: string | null;
    renewed_to?: string | null;
  }[];
  managers: {
    position?: string | null;
    name?: string | null;
    name_en?: string | null;
  }[];
};

export type SourceRecord = {
  id: number;
  source: string;
  kind: string;
  external_key: string;
  tin?: string | null;
  business_id?: string | null;
  source_url: string;
  payload: unknown;
  publish_status: string;
  first_seen_at?: string | null;
  last_seen_at?: string | null;
};

export type ClaimListItem = {
  id: string;
  business_id: string;
  business_name: string;
  tin: string;
  requester_user_id: string;
  status: string;
  requested_at: string;
  reviewed_at?: string | null;
  reviewed_by_user_id?: string | null;
  rejection_reason?: string | null;
  prior_claims: number;
};

export type ConflictListItem = {
  id: number;
  business_id: string;
  business_name: string;
  field: string;
  candidate_value?: unknown;
  candidate_source: string;
  chosen_value?: unknown;
  chosen_source: string;
  rule?: string | null;
  status: string;
  created_at?: string | null;
  resolved_at?: string | null;
};

export type CommandRow = {
  id: number;
  source: string;
  command: string;
  args?: unknown;
  requested_by: string;
  requested_at: string;
  consumed_at?: string | null;
  consumed_by?: string | null;
  result?: string | null;
  error?: string | null;
};

export type EtradeQueue = {
  queued: number;
  running: number;
  failed: number;
  skipped: number;
  due_probes: number;
};

export type PageQueue = {
  queued: number;
  running: number;
  failed: number;
  skipped: number;
};

export type RunStatus = {
  run: { id: string; source: string; status: string };
  counters: Record<string, number>;
  queued: number;
  running: number;
  failed: number;
  skipped: number;
  started_at: string;
  last_heartbeat_at: string;
  throughput_per_second: number;
  eta?: string | null;
  errors: Record<string, number>;
};

export type RangeRow = {
  id: string;
  name: string;
  status: string;
  start_tin: number;
  end_tin: number;
  last_tin: number;
  priority: number;
  probe_count: number;
  hit_count: number;
};

export type RangeCreateInput = {
  prefix?: string;
  start_tin?: number;
  end_tin?: number;
  name?: string;
  priority?: number;
};

export type RangePatchInput = {
  name?: string;
  start_tin?: number;
  end_tin?: number;
  priority?: number;
  status?: "queued" | "paused";
};

export type SurveyInput = {
  anchors?: number[];
  samples?: number;
  min_hit_rate?: number;
  refine?: boolean;
  seed?: boolean;
};

export type ProbeRow = {
  tin: string;
  status: string;
  last_http_status?: number | null;
  last_error?: string | null;
  next_attempt_at?: string | null;
};

export type SourceStatus = {
  source: string;
  display_name: string;
  kind: string;
  trust_rank: number;
  enabled: boolean;
  supports_retry: boolean;
  supports_reindex: boolean;
  control: {
    desired_state: string;
    version: number;
    note: string;
    updated_by: string;
    updated_at: string;
  };
  worker?: WorkerView | null;
  today: { http_requests: number; budget: number };
  queue: EtradeQueue | PageQueue;
  throughput_per_second: number;
  eta?: string | null;
  recent_errors?: ProbeRow[];
  ranges?: RangeRow[];
  latest_run?: RunStatus | null;
  commands: CommandRow[];
};

export type APIList<T> = { data: T[]; meta: PageMeta };
export type APIData<T> = { data: T };
