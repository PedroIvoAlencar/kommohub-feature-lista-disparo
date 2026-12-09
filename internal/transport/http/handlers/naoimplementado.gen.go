// Code generated por scripts/gen-stubs.sh — NÃO EDITE À MÃO.
//
// Base que satisfaz StrictServerInterface respondendo 501 em toda operação.
// O servidor real embute esta struct e sobrescreve o que já está implementado,
// de modo que o contrato pode crescer sem quebrar o build — e uma rota ainda
// não escrita responde "não implementado", que é diferente de 404 e diz a verdade.
//
// Regerar depois de mexer em api/openapi.yaml: make gen-stubs
package handlers

import (
	"context"
	"net/http"

	"github.com/agenciabs7/kommohub/api/gen"
	transport "github.com/agenciabs7/kommohub/internal/transport/http"
)

// NaoImplementado responde 501 em tudo.
type NaoImplementado struct{}

func pendente(op string) error {
	return &transport.ErroAPI{
		Status:  http.StatusNotImplemented,
		Code:    "not_implemented",
		Msg:     "Esta funcionalidade ainda não está disponível nesta versão.",
		Details: map[string]string{"operation": op},
	}
}

func (NaoImplementado) ListAccounts(ctx context.Context, request gen.ListAccountsRequestObject) (gen.ListAccountsResponseObject, error) {
	return nil, pendente("ListAccounts")
}

func (NaoImplementado) CreateAccount(ctx context.Context, request gen.CreateAccountRequestObject) (gen.CreateAccountResponseObject, error) {
	return nil, pendente("CreateAccount")
}

func (NaoImplementado) DeleteAccount(ctx context.Context, request gen.DeleteAccountRequestObject) (gen.DeleteAccountResponseObject, error) {
	return nil, pendente("DeleteAccount")
}

func (NaoImplementado) GetAccount(ctx context.Context, request gen.GetAccountRequestObject) (gen.GetAccountResponseObject, error) {
	return nil, pendente("GetAccount")
}

func (NaoImplementado) GetAgent(ctx context.Context, request gen.GetAgentRequestObject) (gen.GetAgentResponseObject, error) {
	return nil, pendente("GetAgent")
}

func (NaoImplementado) UpdateAgent(ctx context.Context, request gen.UpdateAgentRequestObject) (gen.UpdateAgentResponseObject, error) {
	return nil, pendente("UpdateAgent")
}

func (NaoImplementado) ListAgentModels(ctx context.Context, request gen.ListAgentModelsRequestObject) (gen.ListAgentModelsResponseObject, error) {
	return nil, pendente("ListAgentModels")
}

func (NaoImplementado) RunAgentPlayground(ctx context.Context, request gen.RunAgentPlaygroundRequestObject) (gen.RunAgentPlaygroundResponseObject, error) {
	return nil, pendente("RunAgentPlayground")
}

func (NaoImplementado) ListAgentTools(ctx context.Context, request gen.ListAgentToolsRequestObject) (gen.ListAgentToolsResponseObject, error) {
	return nil, pendente("ListAgentTools")
}

func (NaoImplementado) UpdateAgentTool(ctx context.Context, request gen.UpdateAgentToolRequestObject) (gen.UpdateAgentToolResponseObject, error) {
	return nil, pendente("UpdateAgentTool")
}

func (NaoImplementado) ListAgentVersions(ctx context.Context, request gen.ListAgentVersionsRequestObject) (gen.ListAgentVersionsResponseObject, error) {
	return nil, pendente("ListAgentVersions")
}

func (NaoImplementado) CreateAgentVersion(ctx context.Context, request gen.CreateAgentVersionRequestObject) (gen.CreateAgentVersionResponseObject, error) {
	return nil, pendente("CreateAgentVersion")
}

func (NaoImplementado) RestoreAgentVersion(ctx context.Context, request gen.RestoreAgentVersionRequestObject) (gen.RestoreAgentVersionResponseObject, error) {
	return nil, pendente("RestoreAgentVersion")
}

func (NaoImplementado) ListAPIKeys(ctx context.Context, request gen.ListAPIKeysRequestObject) (gen.ListAPIKeysResponseObject, error) {
	return nil, pendente("ListAPIKeys")
}

func (NaoImplementado) CreateAPIKey(ctx context.Context, request gen.CreateAPIKeyRequestObject) (gen.CreateAPIKeyResponseObject, error) {
	return nil, pendente("CreateAPIKey")
}

func (NaoImplementado) RevokeAPIKey(ctx context.Context, request gen.RevokeAPIKeyRequestObject) (gen.RevokeAPIKeyResponseObject, error) {
	return nil, pendente("RevokeAPIKey")
}

func (NaoImplementado) ListAssignees(ctx context.Context, request gen.ListAssigneesRequestObject) (gen.ListAssigneesResponseObject, error) {
	return nil, pendente("ListAssignees")
}

func (NaoImplementado) GetAssignmentConfig(ctx context.Context, request gen.GetAssignmentConfigRequestObject) (gen.GetAssignmentConfigResponseObject, error) {
	return nil, pendente("GetAssignmentConfig")
}

func (NaoImplementado) SetAssignmentConfig(ctx context.Context, request gen.SetAssignmentConfigRequestObject) (gen.SetAssignmentConfigResponseObject, error) {
	return nil, pendente("SetAssignmentConfig")
}

func (NaoImplementado) GetAuditGuidelines(ctx context.Context, request gen.GetAuditGuidelinesRequestObject) (gen.GetAuditGuidelinesResponseObject, error) {
	return nil, pendente("GetAuditGuidelines")
}

func (NaoImplementado) SetAuditGuidelines(ctx context.Context, request gen.SetAuditGuidelinesRequestObject) (gen.SetAuditGuidelinesResponseObject, error) {
	return nil, pendente("SetAuditGuidelines")
}

func (NaoImplementado) ListAutomations(ctx context.Context, request gen.ListAutomationsRequestObject) (gen.ListAutomationsResponseObject, error) {
	return nil, pendente("ListAutomations")
}

func (NaoImplementado) CreateAutomation(ctx context.Context, request gen.CreateAutomationRequestObject) (gen.CreateAutomationResponseObject, error) {
	return nil, pendente("CreateAutomation")
}

func (NaoImplementado) DeleteAutomation(ctx context.Context, request gen.DeleteAutomationRequestObject) (gen.DeleteAutomationResponseObject, error) {
	return nil, pendente("DeleteAutomation")
}

func (NaoImplementado) GetAutomation(ctx context.Context, request gen.GetAutomationRequestObject) (gen.GetAutomationResponseObject, error) {
	return nil, pendente("GetAutomation")
}

func (NaoImplementado) ToggleAutomation(ctx context.Context, request gen.ToggleAutomationRequestObject) (gen.ToggleAutomationResponseObject, error) {
	return nil, pendente("ToggleAutomation")
}

func (NaoImplementado) UpdateAutomation(ctx context.Context, request gen.UpdateAutomationRequestObject) (gen.UpdateAutomationResponseObject, error) {
	return nil, pendente("UpdateAutomation")
}

func (NaoImplementado) ListAutomationRuns(ctx context.Context, request gen.ListAutomationRunsRequestObject) (gen.ListAutomationRunsResponseObject, error) {
	return nil, pendente("ListAutomationRuns")
}

func (NaoImplementado) SetBudget(ctx context.Context, request gen.SetBudgetRequestObject) (gen.SetBudgetResponseObject, error) {
	return nil, pendente("SetBudget")
}

func (NaoImplementado) ListCadences(ctx context.Context, request gen.ListCadencesRequestObject) (gen.ListCadencesResponseObject, error) {
	return nil, pendente("ListCadences")
}

func (NaoImplementado) CreateCadence(ctx context.Context, request gen.CreateCadenceRequestObject) (gen.CreateCadenceResponseObject, error) {
	return nil, pendente("CreateCadence")
}

func (NaoImplementado) DeleteCadence(ctx context.Context, request gen.DeleteCadenceRequestObject) (gen.DeleteCadenceResponseObject, error) {
	return nil, pendente("DeleteCadence")
}

func (NaoImplementado) GetCadence(ctx context.Context, request gen.GetCadenceRequestObject) (gen.GetCadenceResponseObject, error) {
	return nil, pendente("GetCadence")
}

func (NaoImplementado) UpdateCadence(ctx context.Context, request gen.UpdateCadenceRequestObject) (gen.UpdateCadenceResponseObject, error) {
	return nil, pendente("UpdateCadence")
}

func (NaoImplementado) ListCadenceEnrollments(ctx context.Context, request gen.ListCadenceEnrollmentsRequestObject) (gen.ListCadenceEnrollmentsResponseObject, error) {
	return nil, pendente("ListCadenceEnrollments")
}

func (NaoImplementado) EnrollConversation(ctx context.Context, request gen.EnrollConversationRequestObject) (gen.EnrollConversationResponseObject, error) {
	return nil, pendente("EnrollConversation")
}

func (NaoImplementado) ListContacts(ctx context.Context, request gen.ListContactsRequestObject) (gen.ListContactsResponseObject, error) {
	return nil, pendente("ListContacts")
}

func (NaoImplementado) CreateContact(ctx context.Context, request gen.CreateContactRequestObject) (gen.CreateContactResponseObject, error) {
	return nil, pendente("CreateContact")
}

func (NaoImplementado) GetContact(ctx context.Context, request gen.GetContactRequestObject) (gen.GetContactResponseObject, error) {
	return nil, pendente("GetContact")
}

func (NaoImplementado) UpdateContact(ctx context.Context, request gen.UpdateContactRequestObject) (gen.UpdateContactResponseObject, error) {
	return nil, pendente("UpdateContact")
}

func (NaoImplementado) ListConversations(ctx context.Context, request gen.ListConversationsRequestObject) (gen.ListConversationsResponseObject, error) {
	return nil, pendente("ListConversations")
}

func (NaoImplementado) GetConversation(ctx context.Context, request gen.GetConversationRequestObject) (gen.GetConversationResponseObject, error) {
	return nil, pendente("GetConversation")
}

func (NaoImplementado) SetConversationAssignee(ctx context.Context, request gen.SetConversationAssigneeRequestObject) (gen.SetConversationAssigneeResponseObject, error) {
	return nil, pendente("SetConversationAssignee")
}

func (NaoImplementado) SendAttachments(ctx context.Context, request gen.SendAttachmentsRequestObject) (gen.SendAttachmentsResponseObject, error) {
	return nil, pendente("SendAttachments")
}

func (NaoImplementado) SendVoiceMessage(ctx context.Context, request gen.SendVoiceMessageRequestObject) (gen.SendVoiceMessageResponseObject, error) {
	return nil, pendente("SendVoiceMessage")
}

func (NaoImplementado) DeleteConversationData(ctx context.Context, request gen.DeleteConversationDataRequestObject) (gen.DeleteConversationDataResponseObject, error) {
	return nil, pendente("DeleteConversationData")
}

func (NaoImplementado) PutConversationFieldValue(ctx context.Context, request gen.PutConversationFieldValueRequestObject) (gen.PutConversationFieldValueResponseObject, error) {
	return nil, pendente("PutConversationFieldValue")
}

func (NaoImplementado) ListMessages(ctx context.Context, request gen.ListMessagesRequestObject) (gen.ListMessagesResponseObject, error) {
	return nil, pendente("ListMessages")
}

func (NaoImplementado) SendMessage(ctx context.Context, request gen.SendMessageRequestObject) (gen.SendMessageResponseObject, error) {
	return nil, pendente("SendMessage")
}

func (NaoImplementado) PauseConversation(ctx context.Context, request gen.PauseConversationRequestObject) (gen.PauseConversationResponseObject, error) {
	return nil, pendente("PauseConversation")
}

func (NaoImplementado) ErasePersonalData(ctx context.Context, request gen.ErasePersonalDataRequestObject) (gen.ErasePersonalDataResponseObject, error) {
	return nil, pendente("ErasePersonalData")
}

func (NaoImplementado) ReleaseConversation(ctx context.Context, request gen.ReleaseConversationRequestObject) (gen.ReleaseConversationResponseObject, error) {
	return nil, pendente("ReleaseConversation")
}

func (NaoImplementado) ReprocessConversation(ctx context.Context, request gen.ReprocessConversationRequestObject) (gen.ReprocessConversationResponseObject, error) {
	return nil, pendente("ReprocessConversation")
}

func (NaoImplementado) ResumeConversation(ctx context.Context, request gen.ResumeConversationRequestObject) (gen.ResumeConversationResponseObject, error) {
	return nil, pendente("ResumeConversation")
}

func (NaoImplementado) MoveConversationStage(ctx context.Context, request gen.MoveConversationStageRequestObject) (gen.MoveConversationStageResponseObject, error) {
	return nil, pendente("MoveConversationStage")
}

func (NaoImplementado) ListConversationStageHistory(ctx context.Context, request gen.ListConversationStageHistoryRequestObject) (gen.ListConversationStageHistoryResponseObject, error) {
	return nil, pendente("ListConversationStageHistory")
}

func (NaoImplementado) GenerateSummary(ctx context.Context, request gen.GenerateSummaryRequestObject) (gen.GenerateSummaryResponseObject, error) {
	return nil, pendente("GenerateSummary")
}

func (NaoImplementado) TakeoverConversation(ctx context.Context, request gen.TakeoverConversationRequestObject) (gen.TakeoverConversationResponseObject, error) {
	return nil, pendente("TakeoverConversation")
}

func (NaoImplementado) ListConversationThreads(ctx context.Context, request gen.ListConversationThreadsRequestObject) (gen.ListConversationThreadsResponseObject, error) {
	return nil, pendente("ListConversationThreads")
}

func (NaoImplementado) CreateDataExport(ctx context.Context, request gen.CreateDataExportRequestObject) (gen.CreateDataExportResponseObject, error) {
	return nil, pendente("CreateDataExport")
}

func (NaoImplementado) GetDigestConfig(ctx context.Context, request gen.GetDigestConfigRequestObject) (gen.GetDigestConfigResponseObject, error) {
	return nil, pendente("GetDigestConfig")
}

func (NaoImplementado) SetDigestConfig(ctx context.Context, request gen.SetDigestConfigRequestObject) (gen.SetDigestConfigResponseObject, error) {
	return nil, pendente("SetDigestConfig")
}

func (NaoImplementado) ListDigestRecipients(ctx context.Context, request gen.ListDigestRecipientsRequestObject) (gen.ListDigestRecipientsResponseObject, error) {
	return nil, pendente("ListDigestRecipients")
}

func (NaoImplementado) AddDigestRecipient(ctx context.Context, request gen.AddDigestRecipientRequestObject) (gen.AddDigestRecipientResponseObject, error) {
	return nil, pendente("AddDigestRecipient")
}

func (NaoImplementado) DeleteDigestRecipient(ctx context.Context, request gen.DeleteDigestRecipientRequestObject) (gen.DeleteDigestRecipientResponseObject, error) {
	return nil, pendente("DeleteDigestRecipient")
}

func (NaoImplementado) RunDigest(ctx context.Context, request gen.RunDigestRequestObject) (gen.RunDigestResponseObject, error) {
	return nil, pendente("RunDigest")
}

func (NaoImplementado) ListEnrollments(ctx context.Context, request gen.ListEnrollmentsRequestObject) (gen.ListEnrollmentsResponseObject, error) {
	return nil, pendente("ListEnrollments")
}

func (NaoImplementado) StopEnrollment(ctx context.Context, request gen.StopEnrollmentRequestObject) (gen.StopEnrollmentResponseObject, error) {
	return nil, pendente("StopEnrollment")
}

func (NaoImplementado) StreamEvents(ctx context.Context, request gen.StreamEventsRequestObject) (gen.StreamEventsResponseObject, error) {
	return nil, pendente("StreamEvents")
}

func (NaoImplementado) IssueStreamTicket(ctx context.Context, request gen.IssueStreamTicketRequestObject) (gen.IssueStreamTicketResponseObject, error) {
	return nil, pendente("IssueStreamTicket")
}

func (NaoImplementado) ListFields(ctx context.Context, request gen.ListFieldsRequestObject) (gen.ListFieldsResponseObject, error) {
	return nil, pendente("ListFields")
}

func (NaoImplementado) CreateField(ctx context.Context, request gen.CreateFieldRequestObject) (gen.CreateFieldResponseObject, error) {
	return nil, pendente("CreateField")
}

func (NaoImplementado) DeleteField(ctx context.Context, request gen.DeleteFieldRequestObject) (gen.DeleteFieldResponseObject, error) {
	return nil, pendente("DeleteField")
}

func (NaoImplementado) UpdateField(ctx context.Context, request gen.UpdateFieldRequestObject) (gen.UpdateFieldResponseObject, error) {
	return nil, pendente("UpdateField")
}

func (NaoImplementado) RunFollowupTick(ctx context.Context, request gen.RunFollowupTickRequestObject) (gen.RunFollowupTickResponseObject, error) {
	return nil, pendente("RunFollowupTick")
}

func (NaoImplementado) ListInstagramAccounts(ctx context.Context, request gen.ListInstagramAccountsRequestObject) (gen.ListInstagramAccountsResponseObject, error) {
	return nil, pendente("ListInstagramAccounts")
}

func (NaoImplementado) DisconnectInstagramAccount(ctx context.Context, request gen.DisconnectInstagramAccountRequestObject) (gen.DisconnectInstagramAccountResponseObject, error) {
	return nil, pendente("DisconnectInstagramAccount")
}

func (NaoImplementado) UpdateInstagramAccount(ctx context.Context, request gen.UpdateInstagramAccountRequestObject) (gen.UpdateInstagramAccountResponseObject, error) {
	return nil, pendente("UpdateInstagramAccount")
}

func (NaoImplementado) GetInstagramApp(ctx context.Context, request gen.GetInstagramAppRequestObject) (gen.GetInstagramAppResponseObject, error) {
	return nil, pendente("GetInstagramApp")
}

func (NaoImplementado) SetInstagramApp(ctx context.Context, request gen.SetInstagramAppRequestObject) (gen.SetInstagramAppResponseObject, error) {
	return nil, pendente("SetInstagramApp")
}

func (NaoImplementado) ConnectInstagram(ctx context.Context, request gen.ConnectInstagramRequestObject) (gen.ConnectInstagramResponseObject, error) {
	return nil, pendente("ConnectInstagram")
}

func (NaoImplementado) ListIntegrations(ctx context.Context, request gen.ListIntegrationsRequestObject) (gen.ListIntegrationsResponseObject, error) {
	return nil, pendente("ListIntegrations")
}

func (NaoImplementado) RegenerateHermesKey(ctx context.Context, request gen.RegenerateHermesKeyRequestObject) (gen.RegenerateHermesKeyResponseObject, error) {
	return nil, pendente("RegenerateHermesKey")
}

func (NaoImplementado) GetHermesSettings(ctx context.Context, request gen.GetHermesSettingsRequestObject) (gen.GetHermesSettingsResponseObject, error) {
	return nil, pendente("GetHermesSettings")
}

func (NaoImplementado) SetHermesKey(ctx context.Context, request gen.SetHermesKeyRequestObject) (gen.SetHermesKeyResponseObject, error) {
	return nil, pendente("SetHermesKey")
}

func (NaoImplementado) TestHermes(ctx context.Context, request gen.TestHermesRequestObject) (gen.TestHermesResponseObject, error) {
	return nil, pendente("TestHermes")
}

func (NaoImplementado) GetSalesMachineConfig(ctx context.Context, request gen.GetSalesMachineConfigRequestObject) (gen.GetSalesMachineConfigResponseObject, error) {
	return nil, pendente("GetSalesMachineConfig")
}

func (NaoImplementado) SetSalesMachineStageMap(ctx context.Context, request gen.SetSalesMachineStageMapRequestObject) (gen.SetSalesMachineStageMapResponseObject, error) {
	return nil, pendente("SetSalesMachineStageMap")
}

func (NaoImplementado) DisableIntegration(ctx context.Context, request gen.DisableIntegrationRequestObject) (gen.DisableIntegrationResponseObject, error) {
	return nil, pendente("DisableIntegration")
}

func (NaoImplementado) EnableIntegration(ctx context.Context, request gen.EnableIntegrationRequestObject) (gen.EnableIntegrationResponseObject, error) {
	return nil, pendente("EnableIntegration")
}

func (NaoImplementado) ListIntegrationAccounts(ctx context.Context, request gen.ListIntegrationAccountsRequestObject) (gen.ListIntegrationAccountsResponseObject, error) {
	return nil, pendente("ListIntegrationAccounts")
}

func (NaoImplementado) DisconnectIntegrationAccount(ctx context.Context, request gen.DisconnectIntegrationAccountRequestObject) (gen.DisconnectIntegrationAccountResponseObject, error) {
	return nil, pendente("DisconnectIntegrationAccount")
}

func (NaoImplementado) UpdateIntegrationAccount(ctx context.Context, request gen.UpdateIntegrationAccountRequestObject) (gen.UpdateIntegrationAccountResponseObject, error) {
	return nil, pendente("UpdateIntegrationAccount")
}

func (NaoImplementado) SyncIntegrationAccount(ctx context.Context, request gen.SyncIntegrationAccountRequestObject) (gen.SyncIntegrationAccountResponseObject, error) {
	return nil, pendente("SyncIntegrationAccount")
}

func (NaoImplementado) GetIntegrationApp(ctx context.Context, request gen.GetIntegrationAppRequestObject) (gen.GetIntegrationAppResponseObject, error) {
	return nil, pendente("GetIntegrationApp")
}

func (NaoImplementado) SetIntegrationApp(ctx context.Context, request gen.SetIntegrationAppRequestObject) (gen.SetIntegrationAppResponseObject, error) {
	return nil, pendente("SetIntegrationApp")
}

func (NaoImplementado) ConnectIntegration(ctx context.Context, request gen.ConnectIntegrationRequestObject) (gen.ConnectIntegrationResponseObject, error) {
	return nil, pendente("ConnectIntegration")
}

func (NaoImplementado) ListKommoUsers(ctx context.Context, request gen.ListKommoUsersRequestObject) (gen.ListKommoUsersResponseObject, error) {
	return nil, pendente("ListKommoUsers")
}

func (NaoImplementado) ListLeadImports(ctx context.Context, request gen.ListLeadImportsRequestObject) (gen.ListLeadImportsResponseObject, error) {
	return nil, pendente("ListLeadImports")
}

func (NaoImplementado) UploadLeadImport(ctx context.Context, request gen.UploadLeadImportRequestObject) (gen.UploadLeadImportResponseObject, error) {
	return nil, pendente("UploadLeadImport")
}

func (NaoImplementado) DeleteLeadImport(ctx context.Context, request gen.DeleteLeadImportRequestObject) (gen.DeleteLeadImportResponseObject, error) {
	return nil, pendente("DeleteLeadImport")
}

func (NaoImplementado) GetLeadImport(ctx context.Context, request gen.GetLeadImportRequestObject) (gen.GetLeadImportResponseObject, error) {
	return nil, pendente("GetLeadImport")
}

func (NaoImplementado) CancelLeadImport(ctx context.Context, request gen.CancelLeadImportRequestObject) (gen.CancelLeadImportResponseObject, error) {
	return nil, pendente("CancelLeadImport")
}

func (NaoImplementado) ExecuteLeadImport(ctx context.Context, request gen.ExecuteLeadImportRequestObject) (gen.ExecuteLeadImportResponseObject, error) {
	return nil, pendente("ExecuteLeadImport")
}

func (NaoImplementado) SetLeadImportMapping(ctx context.Context, request gen.SetLeadImportMappingRequestObject) (gen.SetLeadImportMappingResponseObject, error) {
	return nil, pendente("SetLeadImportMapping")
}

func (NaoImplementado) ReparseLeadImport(ctx context.Context, request gen.ReparseLeadImportRequestObject) (gen.ReparseLeadImportResponseObject, error) {
	return nil, pendente("ReparseLeadImport")
}

func (NaoImplementado) GetLeadImportReport(ctx context.Context, request gen.GetLeadImportReportRequestObject) (gen.GetLeadImportReportResponseObject, error) {
	return nil, pendente("GetLeadImportReport")
}

func (NaoImplementado) ListLeadImportRows(ctx context.Context, request gen.ListLeadImportRowsRequestObject) (gen.ListLeadImportRowsResponseObject, error) {
	return nil, pendente("ListLeadImportRows")
}

func (NaoImplementado) ListLeads(ctx context.Context, request gen.ListLeadsRequestObject) (gen.ListLeadsResponseObject, error) {
	return nil, pendente("ListLeads")
}

func (NaoImplementado) CreateLead(ctx context.Context, request gen.CreateLeadRequestObject) (gen.CreateLeadResponseObject, error) {
	return nil, pendente("CreateLead")
}

func (NaoImplementado) GetLead(ctx context.Context, request gen.GetLeadRequestObject) (gen.GetLeadResponseObject, error) {
	return nil, pendente("GetLead")
}

func (NaoImplementado) UpdateLead(ctx context.Context, request gen.UpdateLeadRequestObject) (gen.UpdateLeadResponseObject, error) {
	return nil, pendente("UpdateLead")
}

func (NaoImplementado) ListMembers(ctx context.Context, request gen.ListMembersRequestObject) (gen.ListMembersResponseObject, error) {
	return nil, pendente("ListMembers")
}

func (NaoImplementado) AddMember(ctx context.Context, request gen.AddMemberRequestObject) (gen.AddMemberResponseObject, error) {
	return nil, pendente("AddMember")
}

func (NaoImplementado) RemoveMember(ctx context.Context, request gen.RemoveMemberRequestObject) (gen.RemoveMemberResponseObject, error) {
	return nil, pendente("RemoveMember")
}

func (NaoImplementado) UpdateMember(ctx context.Context, request gen.UpdateMemberRequestObject) (gen.UpdateMemberResponseObject, error) {
	return nil, pendente("UpdateMember")
}

func (NaoImplementado) ResetMemberPassword(ctx context.Context, request gen.ResetMemberPasswordRequestObject) (gen.ResetMemberPasswordResponseObject, error) {
	return nil, pendente("ResetMemberPassword")
}

func (NaoImplementado) ListNotificationPrefs(ctx context.Context, request gen.ListNotificationPrefsRequestObject) (gen.ListNotificationPrefsResponseObject, error) {
	return nil, pendente("ListNotificationPrefs")
}

func (NaoImplementado) SetNotificationPref(ctx context.Context, request gen.SetNotificationPrefRequestObject) (gen.SetNotificationPrefResponseObject, error) {
	return nil, pendente("SetNotificationPref")
}

func (NaoImplementado) ListNotifications(ctx context.Context, request gen.ListNotificationsRequestObject) (gen.ListNotificationsResponseObject, error) {
	return nil, pendente("ListNotifications")
}

func (NaoImplementado) MarkAllNotificationsRead(ctx context.Context, request gen.MarkAllNotificationsReadRequestObject) (gen.MarkAllNotificationsReadResponseObject, error) {
	return nil, pendente("MarkAllNotificationsRead")
}

func (NaoImplementado) MarkNotificationRead(ctx context.Context, request gen.MarkNotificationReadRequestObject) (gen.MarkNotificationReadResponseObject, error) {
	return nil, pendente("MarkNotificationRead")
}

func (NaoImplementado) ListOutboundPacing(ctx context.Context, request gen.ListOutboundPacingRequestObject) (gen.ListOutboundPacingResponseObject, error) {
	return nil, pendente("ListOutboundPacing")
}

func (NaoImplementado) UpdateOutboundPacing(ctx context.Context, request gen.UpdateOutboundPacingRequestObject) (gen.UpdateOutboundPacingResponseObject, error) {
	return nil, pendente("UpdateOutboundPacing")
}

func (NaoImplementado) ResumeOutboundPacing(ctx context.Context, request gen.ResumeOutboundPacingRequestObject) (gen.ResumeOutboundPacingResponseObject, error) {
	return nil, pendente("ResumeOutboundPacing")
}

func (NaoImplementado) ListOutboundQueue(ctx context.Context, request gen.ListOutboundQueueRequestObject) (gen.ListOutboundQueueResponseObject, error) {
	return nil, pendente("ListOutboundQueue")
}

func (NaoImplementado) GetOverview(ctx context.Context, request gen.GetOverviewRequestObject) (gen.GetOverviewResponseObject, error) {
	return nil, pendente("GetOverview")
}

func (NaoImplementado) ListPipelines(ctx context.Context, request gen.ListPipelinesRequestObject) (gen.ListPipelinesResponseObject, error) {
	return nil, pendente("ListPipelines")
}

func (NaoImplementado) CreatePipeline(ctx context.Context, request gen.CreatePipelineRequestObject) (gen.CreatePipelineResponseObject, error) {
	return nil, pendente("CreatePipeline")
}

func (NaoImplementado) DeletePipeline(ctx context.Context, request gen.DeletePipelineRequestObject) (gen.DeletePipelineResponseObject, error) {
	return nil, pendente("DeletePipeline")
}

func (NaoImplementado) UpdatePipeline(ctx context.Context, request gen.UpdatePipelineRequestObject) (gen.UpdatePipelineResponseObject, error) {
	return nil, pendente("UpdatePipeline")
}

func (NaoImplementado) GetStageLeadCounts(ctx context.Context, request gen.GetStageLeadCountsRequestObject) (gen.GetStageLeadCountsResponseObject, error) {
	return nil, pendente("GetStageLeadCounts")
}

func (NaoImplementado) ListStages(ctx context.Context, request gen.ListStagesRequestObject) (gen.ListStagesResponseObject, error) {
	return nil, pendente("ListStages")
}

func (NaoImplementado) CreateStage(ctx context.Context, request gen.CreateStageRequestObject) (gen.CreateStageResponseObject, error) {
	return nil, pendente("CreateStage")
}

func (NaoImplementado) ReorderStages(ctx context.Context, request gen.ReorderStagesRequestObject) (gen.ReorderStagesResponseObject, error) {
	return nil, pendente("ReorderStages")
}

func (NaoImplementado) ListProducts(ctx context.Context, request gen.ListProductsRequestObject) (gen.ListProductsResponseObject, error) {
	return nil, pendente("ListProducts")
}

func (NaoImplementado) CreateProduct(ctx context.Context, request gen.CreateProductRequestObject) (gen.CreateProductResponseObject, error) {
	return nil, pendente("CreateProduct")
}

func (NaoImplementado) UploadProductMedia(ctx context.Context, request gen.UploadProductMediaRequestObject) (gen.UploadProductMediaResponseObject, error) {
	return nil, pendente("UploadProductMedia")
}

func (NaoImplementado) DeleteProduct(ctx context.Context, request gen.DeleteProductRequestObject) (gen.DeleteProductResponseObject, error) {
	return nil, pendente("DeleteProduct")
}

func (NaoImplementado) UpdateProduct(ctx context.Context, request gen.UpdateProductRequestObject) (gen.UpdateProductResponseObject, error) {
	return nil, pendente("UpdateProduct")
}

func (NaoImplementado) ReplicateConfig(ctx context.Context, request gen.ReplicateConfigRequestObject) (gen.ReplicateConfigResponseObject, error) {
	return nil, pendente("ReplicateConfig")
}

func (NaoImplementado) GetRetention(ctx context.Context, request gen.GetRetentionRequestObject) (gen.GetRetentionResponseObject, error) {
	return nil, pendente("GetRetention")
}

func (NaoImplementado) SetRetention(ctx context.Context, request gen.SetRetentionRequestObject) (gen.SetRetentionResponseObject, error) {
	return nil, pendente("SetRetention")
}

func (NaoImplementado) GetSalesMachineMetrics(ctx context.Context, request gen.GetSalesMachineMetricsRequestObject) (gen.GetSalesMachineMetricsResponseObject, error) {
	return nil, pendente("GetSalesMachineMetrics")
}

func (NaoImplementado) GetSettings(ctx context.Context, request gen.GetSettingsRequestObject) (gen.GetSettingsResponseObject, error) {
	return nil, pendente("GetSettings")
}

func (NaoImplementado) SetDeepseekKey(ctx context.Context, request gen.SetDeepseekKeyRequestObject) (gen.SetDeepseekKeyResponseObject, error) {
	return nil, pendente("SetDeepseekKey")
}

func (NaoImplementado) TestDeepseekKey(ctx context.Context, request gen.TestDeepseekKeyRequestObject) (gen.TestDeepseekKeyResponseObject, error) {
	return nil, pendente("TestDeepseekKey")
}

func (NaoImplementado) SetElevenlabs(ctx context.Context, request gen.SetElevenlabsRequestObject) (gen.SetElevenlabsResponseObject, error) {
	return nil, pendente("SetElevenlabs")
}

func (NaoImplementado) TestElevenlabs(ctx context.Context, request gen.TestElevenlabsRequestObject) (gen.TestElevenlabsResponseObject, error) {
	return nil, pendente("TestElevenlabs")
}

func (NaoImplementado) SetKommoToken(ctx context.Context, request gen.SetKommoTokenRequestObject) (gen.SetKommoTokenResponseObject, error) {
	return nil, pendente("SetKommoToken")
}

func (NaoImplementado) SetMcpProdutos(ctx context.Context, request gen.SetMcpProdutosRequestObject) (gen.SetMcpProdutosResponseObject, error) {
	return nil, pendente("SetMcpProdutos")
}

func (NaoImplementado) TestMcpProdutos(ctx context.Context, request gen.TestMcpProdutosRequestObject) (gen.TestMcpProdutosResponseObject, error) {
	return nil, pendente("TestMcpProdutos")
}

func (NaoImplementado) SetOpenaiKey(ctx context.Context, request gen.SetOpenaiKeyRequestObject) (gen.SetOpenaiKeyResponseObject, error) {
	return nil, pendente("SetOpenaiKey")
}

func (NaoImplementado) TestOpenaiKey(ctx context.Context, request gen.TestOpenaiKeyRequestObject) (gen.TestOpenaiKeyResponseObject, error) {
	return nil, pendente("TestOpenaiKey")
}

func (NaoImplementado) SetUazapiSettings(ctx context.Context, request gen.SetUazapiSettingsRequestObject) (gen.SetUazapiSettingsResponseObject, error) {
	return nil, pendente("SetUazapiSettings")
}

func (NaoImplementado) TestUazapiConnection(ctx context.Context, request gen.TestUazapiConnectionRequestObject) (gen.TestUazapiConnectionResponseObject, error) {
	return nil, pendente("TestUazapiConnection")
}

func (NaoImplementado) ListAllStages(ctx context.Context, request gen.ListAllStagesRequestObject) (gen.ListAllStagesResponseObject, error) {
	return nil, pendente("ListAllStages")
}

func (NaoImplementado) DeleteStage(ctx context.Context, request gen.DeleteStageRequestObject) (gen.DeleteStageResponseObject, error) {
	return nil, pendente("DeleteStage")
}

func (NaoImplementado) UpdateStage(ctx context.Context, request gen.UpdateStageRequestObject) (gen.UpdateStageResponseObject, error) {
	return nil, pendente("UpdateStage")
}

func (NaoImplementado) ListSummaries(ctx context.Context, request gen.ListSummariesRequestObject) (gen.ListSummariesResponseObject, error) {
	return nil, pendente("ListSummaries")
}

func (NaoImplementado) ReauditSummaries(ctx context.Context, request gen.ReauditSummariesRequestObject) (gen.ReauditSummariesResponseObject, error) {
	return nil, pendente("ReauditSummaries")
}

func (NaoImplementado) RunSummaries(ctx context.Context, request gen.RunSummariesRequestObject) (gen.RunSummariesResponseObject, error) {
	return nil, pendente("RunSummaries")
}

func (NaoImplementado) ApplySyncChanges(ctx context.Context, request gen.ApplySyncChangesRequestObject) (gen.ApplySyncChangesResponseObject, error) {
	return nil, pendente("ApplySyncChanges")
}

func (NaoImplementado) GetSyncDiff(ctx context.Context, request gen.GetSyncDiffRequestObject) (gen.GetSyncDiffResponseObject, error) {
	return nil, pendente("GetSyncDiff")
}

func (NaoImplementado) RunSyncImport(ctx context.Context, request gen.RunSyncImportRequestObject) (gen.RunSyncImportResponseObject, error) {
	return nil, pendente("RunSyncImport")
}

func (NaoImplementado) ListTags(ctx context.Context, request gen.ListTagsRequestObject) (gen.ListTagsResponseObject, error) {
	return nil, pendente("ListTags")
}

func (NaoImplementado) GetUsage(ctx context.Context, request gen.GetUsageRequestObject) (gen.GetUsageResponseObject, error) {
	return nil, pendente("GetUsage")
}

func (NaoImplementado) ConnectWhatsapp(ctx context.Context, request gen.ConnectWhatsappRequestObject) (gen.ConnectWhatsappResponseObject, error) {
	return nil, pendente("ConnectWhatsapp")
}

func (NaoImplementado) DisconnectWhatsapp(ctx context.Context, request gen.DisconnectWhatsappRequestObject) (gen.DisconnectWhatsappResponseObject, error) {
	return nil, pendente("DisconnectWhatsapp")
}

func (NaoImplementado) ListWhatsappNumbers(ctx context.Context, request gen.ListWhatsappNumbersRequestObject) (gen.ListWhatsappNumbersResponseObject, error) {
	return nil, pendente("ListWhatsappNumbers")
}

func (NaoImplementado) AddWhatsappNumber(ctx context.Context, request gen.AddWhatsappNumberRequestObject) (gen.AddWhatsappNumberResponseObject, error) {
	return nil, pendente("AddWhatsappNumber")
}

func (NaoImplementado) ListAvailableWhatsappNumbers(ctx context.Context, request gen.ListAvailableWhatsappNumbersRequestObject) (gen.ListAvailableWhatsappNumbersResponseObject, error) {
	return nil, pendente("ListAvailableWhatsappNumbers")
}

func (NaoImplementado) ProvisionWhatsappNumber(ctx context.Context, request gen.ProvisionWhatsappNumberRequestObject) (gen.ProvisionWhatsappNumberResponseObject, error) {
	return nil, pendente("ProvisionWhatsappNumber")
}

func (NaoImplementado) RemoveWhatsappNumber(ctx context.Context, request gen.RemoveWhatsappNumberRequestObject) (gen.RemoveWhatsappNumberResponseObject, error) {
	return nil, pendente("RemoveWhatsappNumber")
}

func (NaoImplementado) UpdateWhatsappNumberSettings(ctx context.Context, request gen.UpdateWhatsappNumberSettingsRequestObject) (gen.UpdateWhatsappNumberSettingsResponseObject, error) {
	return nil, pendente("UpdateWhatsappNumberSettings")
}

func (NaoImplementado) ScanWhatsapp(ctx context.Context, request gen.ScanWhatsappRequestObject) (gen.ScanWhatsappResponseObject, error) {
	return nil, pendente("ScanWhatsapp")
}

func (NaoImplementado) GetWhatsappStatus(ctx context.Context, request gen.GetWhatsappStatusRequestObject) (gen.GetWhatsappStatusResponseObject, error) {
	return nil, pendente("GetWhatsappStatus")
}

func (NaoImplementado) SyncWhatsappWebhook(ctx context.Context, request gen.SyncWhatsappWebhookRequestObject) (gen.SyncWhatsappWebhookResponseObject, error) {
	return nil, pendente("SyncWhatsappWebhook")
}

func (NaoImplementado) ForgotPassword(ctx context.Context, request gen.ForgotPasswordRequestObject) (gen.ForgotPasswordResponseObject, error) {
	return nil, pendente("ForgotPassword")
}

func (NaoImplementado) LoginUser(ctx context.Context, request gen.LoginUserRequestObject) (gen.LoginUserResponseObject, error) {
	return nil, pendente("LoginUser")
}

func (NaoImplementado) LogoutUser(ctx context.Context, request gen.LogoutUserRequestObject) (gen.LogoutUserResponseObject, error) {
	return nil, pendente("LogoutUser")
}

func (NaoImplementado) EnrollMfa(ctx context.Context, request gen.EnrollMfaRequestObject) (gen.EnrollMfaResponseObject, error) {
	return nil, pendente("EnrollMfa")
}

func (NaoImplementado) VerifyMfa(ctx context.Context, request gen.VerifyMfaRequestObject) (gen.VerifyMfaResponseObject, error) {
	return nil, pendente("VerifyMfa")
}

func (NaoImplementado) RefreshToken(ctx context.Context, request gen.RefreshTokenRequestObject) (gen.RefreshTokenResponseObject, error) {
	return nil, pendente("RefreshToken")
}

func (NaoImplementado) ResetPassword(ctx context.Context, request gen.ResetPasswordRequestObject) (gen.ResetPasswordResponseObject, error) {
	return nil, pendente("ResetPassword")
}

func (NaoImplementado) SignUpUser(ctx context.Context, request gen.SignUpUserRequestObject) (gen.SignUpUserResponseObject, error) {
	return nil, pendente("SignUpUser")
}

func (NaoImplementado) TestKommoConnection(ctx context.Context, request gen.TestKommoConnectionRequestObject) (gen.TestKommoConnectionResponseObject, error) {
	return nil, pendente("TestKommoConnection")
}

func (NaoImplementado) GetCurrentUser(ctx context.Context, request gen.GetCurrentUserRequestObject) (gen.GetCurrentUserResponseObject, error) {
	return nil, pendente("GetCurrentUser")
}

func (NaoImplementado) GetMyPermissions(ctx context.Context, request gen.GetMyPermissionsRequestObject) (gen.GetMyPermissionsResponseObject, error) {
	return nil, pendente("GetMyPermissions")
}

func (NaoImplementado) InstagramOAuthCallback(ctx context.Context, request gen.InstagramOAuthCallbackRequestObject) (gen.InstagramOAuthCallbackResponseObject, error) {
	return nil, pendente("InstagramOAuthCallback")
}

func (NaoImplementado) TriggerAutomationWebhook(ctx context.Context, request gen.TriggerAutomationWebhookRequestObject) (gen.TriggerAutomationWebhookResponseObject, error) {
	return nil, pendente("TriggerAutomationWebhook")
}

func (NaoImplementado) VerifyInstagramWebhook(ctx context.Context, request gen.VerifyInstagramWebhookRequestObject) (gen.VerifyInstagramWebhookResponseObject, error) {
	return nil, pendente("VerifyInstagramWebhook")
}

func (NaoImplementado) ReceiveInstagramWebhook(ctx context.Context, request gen.ReceiveInstagramWebhookRequestObject) (gen.ReceiveInstagramWebhookResponseObject, error) {
	return nil, pendente("ReceiveInstagramWebhook")
}

func (NaoImplementado) ReceiveIntegrationEvent(ctx context.Context, request gen.ReceiveIntegrationEventRequestObject) (gen.ReceiveIntegrationEventResponseObject, error) {
	return nil, pendente("ReceiveIntegrationEvent")
}

func (NaoImplementado) ReceiveKommoWebhook(ctx context.Context, request gen.ReceiveKommoWebhookRequestObject) (gen.ReceiveKommoWebhookResponseObject, error) {
	return nil, pendente("ReceiveKommoWebhook")
}

func (NaoImplementado) ReceiveWhatsappWebhook(ctx context.Context, request gen.ReceiveWhatsappWebhookRequestObject) (gen.ReceiveWhatsappWebhookResponseObject, error) {
	return nil, pendente("ReceiveWhatsappWebhook")
}
