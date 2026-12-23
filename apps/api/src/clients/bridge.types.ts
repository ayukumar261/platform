export interface CallRequest {
  callId: string;
  to: string;
  provider: string;
  providerAgentId: string;
}

export interface Bridge {
  createCall(request: CallRequest): Promise<void>;
}
