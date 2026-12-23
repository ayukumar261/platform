export interface CallRequest {
  callId: string;
  from: string;
  to: string;
  carrier: string;
  provider: string;
  providerAgentId: string;
}

export interface Bridge {
  createCall(request: CallRequest): Promise<void>;
}
