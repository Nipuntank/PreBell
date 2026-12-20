/** AI chat shapes. */
export interface AiStatus {
  configured: boolean; chatModel?: string; fastModel?: string; searchesToday?: number; searchCap?: number; message?: string;
}

export interface ChatSession { id: number; channel: string; title: string | null; startedAt: string; updatedAt: string; messageCount: number }
export interface ChatSource { url: string; title?: string | null }
export interface ChatTool { id?: string; name: string; label?: string; summary?: string | null; status?: 'start' | 'done' | 'error' }
export interface ChatMessage {
  id?: number; role: 'user' | 'assistant'; text: string; tools: ChatTool[]; sources: ChatSource[]; createdAt?: string;
  streaming?: boolean; error?: string | null;
}
