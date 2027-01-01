package graphql

import (
	"strings"

	"github.com/vektah/gqlparser/v2/ast"
)

// Every field of Query and Mutation is in one of these two lists, and a test
// fails when one is in neither. Until it is added, only admins can use it.

// adminFields manage the garden's settings, connections and secrets.
var adminFields = names(`
	updateWorkspace aiConnections saveAIConnection saveAIFeatureBindings deleteAIConnection
	testAIConnection discoverAIModels sensorSources saveHomeAssistant discoverSoilSensors
	addSoilSensors saveSoilSensor removeSoilSensor restoreSoilChannel removeSensorSource
	rotateSensorToken saveWatchSettings agentSettings saveAgentGrant rotateAgentCredential
	revokeAgentGrant decideAgentAction requestExport exportJob
	integrations saveEmailIntegration testEmailIntegration savePlantNetIntegration
	testPlantNetIntegration removeIntegration
`)

// everyoneFields are for every member of the garden.
var everyoneFields = names(`
	analysisRun calendarEvents careAgenda careProfile careProfiles gardenKnowledge
	gardenPlaces gardenWatch journal locations notifications pendingUploads photoChecks plant
	plantingBoard plantingEvents plantingPlan plantingPlans plantingSchedule plants
	previewCarePlan providerCapabilities purchase purchases session soilSeries sources
	spending suggestions tags todayOverview workspace

	acceptSuggestion addPlantingToGarden archivePlant archiveTag askGarden askPlantingPlanner
	attachPhoto attachReceipt cancelAnalysis cancelPlantingPlan changePlantingPlanState
	chatGarden completeOccurrence completePlantingAction confirmPlantingSchedule
	correctOccurrenceCompletion createCarePlan createCareProfileDraft createLocation
	createPlant createPlantingAction createPlantingPlan createPurchase createSource createTag
	deleteCareProfileDraft deleteMeasurement deletePhoto deletePlantingAction detachReceipt
	dismissPhotoCheck dismissPlantingAction dismissRainReview dismissSuggestion finalizeUpload
	markNotificationRead priceAcquisition publishCareProfile purgePlant recordAcquisition
	recordActivity recordMeasurement recordRain refreshGardenKnowledge refreshPlantingGuidance
	requestAnalysis requestGardenBrief requestPhotoCheck reserveUpload restorePlant
	restorePlantingPlan retireCareProfileVersion retireSource saveGardenKnowledgeSettings
	savePlantWatch setPlantContext setPlantTags skipOccurrence snoozeOccurrence
	updateAcquisition updateActivity updateCarePlan updateCareProfileDraft updateLocation
	updateMeasurement updatePhoto updatePlant updatePlantingAction updatePlantingPlan
	updatePurchase updateSource updateTag voidActivity voidPurchase voidRain
`)

func names(list string) map[string]bool {
	out := map[string]bool{}
	for _, name := range strings.Fields(list) {
		out[name] = true
	}
	return out
}

// needsAdmin looks at the names of the fields an operation starts with, so an
// alias or fragment hides nothing.
func needsAdmin(set ast.SelectionSet) bool {
	for _, selection := range set {
		switch n := selection.(type) {
		case *ast.Field:
			if !everyoneFields[n.Name] && !strings.HasPrefix(n.Name, "__") {
				return true
			}
		case *ast.InlineFragment:
			if needsAdmin(n.SelectionSet) {
				return true
			}
		case *ast.FragmentSpread:
			if n.Definition == nil || needsAdmin(n.Definition.SelectionSet) {
				return true
			}
		}
	}
	return false
}
