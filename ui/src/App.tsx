import { Route, Routes } from 'react-router-dom';
import { AppShell } from './components/AppShell';
import { OverviewPage } from './pages/OverviewPage';
import { ApiReferencePage } from './pages/ApiReferencePage';
import { GlossaryPage } from './pages/knowledge/GlossaryPage';
import { AboutPage } from './pages/knowledge/AboutPage';
import { ToolsFrameworksPage } from './pages/knowledge/ToolsFrameworksPage';
import { CodeExplainerPage } from './pages/knowledge/CodeExplainerPage';
import { LearnPage } from './pages/LearnPage';
import { NotFoundPage } from './pages/NotFoundPage';
import { InboxPage } from './pages/reviewer/InboxPage';
import { ApprovalDetailPage } from './pages/reviewer/ApprovalDetailPage';

/** Route table. One route per menu item in AppShell. */
export default function App() {
  return (
    <Routes>
      <Route element={<AppShell />}>
        <Route index element={<OverviewPage />} />
        <Route path="api" element={<ApiReferencePage />} />
        <Route path="knowledge/glossary" element={<GlossaryPage />} />
        <Route path="knowledge/about" element={<AboutPage />} />
        <Route path="knowledge/tools" element={<ToolsFrameworksPage />} />
        <Route path="knowledge/code" element={<CodeExplainerPage />} />
        <Route path="learn" element={<LearnPage />} />
        <Route path="inbox" element={<InboxPage />} />
        <Route path="approvals/:approvalId" element={<ApprovalDetailPage />} />
        <Route path="*" element={<NotFoundPage />} />
      </Route>
    </Routes>
  );
}
