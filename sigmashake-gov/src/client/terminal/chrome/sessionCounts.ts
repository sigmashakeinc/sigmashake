interface CountableSession {
  dormant?: boolean;
}

export interface SessionCounts {
  liveSessions: number;
  dormantSessions: number;
}

export function countSessions(rows: readonly CountableSession[]): SessionCounts {
  return {
    liveSessions: rows.filter((session) => session.dormant !== true).length,
    dormantSessions: rows.filter((session) => session.dormant === true).length,
  };
}
