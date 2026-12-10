export enum LogSeverity {
  Warning = "warning",
  Error = "error",
}
export enum LogPhase {
  Runtime = "runtime",
  Installation = "installation",
}
export enum LogAction {
  OpenFile = "open_file",
  ServerSettings = "server_settings",
}

export interface LogAlertAction {
  type: LogAction;
  path?: string;
}

export interface LogMatch {
  value: string;
  regex?: boolean;
  ignore_case?: boolean;
}

export interface LogAlert {
  title: string;
  message: string;
  severity: LogSeverity;
  phase?: LogPhase;
  any: LogMatch[];
  action?: LogAlertAction;
}

export interface DetectedLogAlert {
  id: string;
  rule_key: string;
  execution_id: string;
  phase: LogPhase;
  title: string;
  message: string;
  severity: LogSeverity;
  action?: LogAlertAction;
  detected_at: number;
  line?: string;
}
