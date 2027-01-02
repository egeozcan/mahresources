// CSRF token wiring — imported first so window.fetch is wrapped before any
// other module can capture a reference to it.
import './csrf.js';
import { initMahMetaEditorsSDK } from './schema-editor/plugin-meta-editor-sdk.ts';
import './schema-editor/plugin-meta-editor-host.ts';
import { bulkAction } from './components/bulkAction.js';
import { mountSingleEntitySelector } from './selector/mountEntitySelector.js';

// Import Alpine.js and plugins
import Alpine from 'alpinejs';
import morph from '@alpinejs/morph';
import collapse from './utils/collapseSettles.js';
import focus from '@alpinejs/focus';

// Workaround: Alpine's x-trap (focus-trap) doesn't support shadow DOM.
// focus-trap resolves composedPath()[0] for shadow hosts, getting a deep
// shadow DOM element that container.contains() can't find.  This causes
// focus to be stolen and Tab navigation to break inside shadow DOM.
// We intercept focusin and Tab keydown in capture phase (before focus-trap)
// to let the browser handle shadow DOM focus natively.
function _isShadowFocusInTrap(e) {
  const t = e.target;
  if (!(t instanceof HTMLElement) || !t.shadowRoot) return false;
  if (e.composedPath()[0] === t) return false;
  let el = t;
  while (el) {
    for (const a of el.attributes) {
      if (a.name === 'x-trap' || a.name.startsWith('x-trap.')) return true;
    }
    el = el.parentElement;
  }
  return false;
}
document.addEventListener('focusin', (e) => {
  if (_isShadowFocusInTrap(e)) e.stopImmediatePropagation();
}, true);
document.addEventListener('keydown', (e) => {
  if (e.key === 'Tab' && _isShadowFocusInTrap(e)) e.stopImmediatePropagation();
}, true);

// Import utility functions and expose them globally
import {
  abortableFetch,
  isUndef,
  isNumeric,
  pick,
  setCheckBox,
  updateClipboard,
  parseQueryParams,
  addMetaToGroup,
  addMetaToResource,
  errorMessageFromResponse
} from './index.js';

// Import tableMaker
import { renderJsonTable, renderResultSetTable } from './tableMaker.js';

// Import Alpine components
import {
  creatableEntitySelector,
  dynamicEntitySelector,
  multiEntitySelector,
  singleEntitySelector,
  tagEditorSelector,
  tagFieldSelector,
} from './components/profiledAutocompleter.js';
import { selectorFormParameters } from './components/selectorFormParameters.js';
import { confirmAction } from './components/confirmAction.js';
import { descriptionEditor } from './components/descriptionEditor.js';
import { confirmGroupDelete } from './components/confirmGroupDelete.js';
import { freeFields, generateParamNameForMeta, getJSONValue, getJSONOrObjValue } from './components/freeFields.js';
import { registerBulkSelectionStore, bulkSelectionForms, selectableItem, setupBulkSelectionListeners } from './components/bulkSelection.js';
import { registerSavedSettingStore } from './components/storeConfig.js';
import { globalSearch } from './components/globalSearch.js';
import { registerLightboxStore } from './components/lightbox.js';
import { registerTemplateEditorStore, guardTemplateEditor } from './components/templateEditorStore.js';
import { registerEntityPickerStore } from './components/picker/index.js';
import { registerPasteUploadStore, setupPasteListener, setupDropListener } from './components/pasteUpload.js';
import { registerConfirmDialogStore } from './components/confirmDialog.js';
import { registerGenerationDisclosureStore } from './components/generationDisclosure.js';
import { registerComparePixelDiffStore, writeComparePixelDiffLabel } from './components/comparePixelDiffStore.js';
import { loadImageCompare } from './components/imageCompareLoader.js';
import { mountSharedSpreadsheets } from './components/spreadsheetLoader.js';
import { setupHoverCard } from './components/hoverCard.js';
import { startCustomCSSHoist } from './utils/customCssHoist.js';
import { startAdjacentLabels } from './utils/adjacentLabels.js';
import { multiSort } from './components/multiSort.js';
import { jobCenter } from './components/jobCenter.js';
import { jobPanel } from './components/jobPanel.js';
import { assistantPanel } from './components/assistant/assistantPanel.js';
import { assistantCard, assistantSave } from './components/assistant/assistantCard.js';
import { assistantChart, assistantTable } from './components/assistant/parts.js';
import { jobList, jobBulkCommands, jobDismissAll, jobFilterTimes, jobSummary } from './components/jobList.js';
import { compareView } from './components/compareView.js';
import { versionCompareSelection } from './components/versionCompareSelection.js';
import { groupCompareView } from './components/groupCompareView.js';
import { imageCropper } from './components/imageCropper.js';
import { videoTrimmer } from './components/videoTrimmer.js';
import { customThumbnail } from './components/customThumbnail.js';
import { imageActions } from './components/imageActions.js';
import { textDiff } from './components/textDiff.js';
import { blockEditor } from './components/blockEditor.js';
import { installLogoutDraftClear } from './components/blockDrafts.js';
import { blockText, blockHeading, blockDivider, blockTodos, blockGallery, blockReferences, blockTable, blockSpreadsheet, blockCalendar, eventModal, blockPlugin, blockApp } from './components/blocks/index.js';
import { sharedTodos } from './components/sharedTodos.js';
import { sharedCalendar } from './components/sharedCalendar.js';
import { codeEditor } from './components/codeEditor.js';
import { markdownEditor } from './components/markdownEditor.js';
import { templateGeneration } from './components/templateGeneration.js';
import { templatePreviewContext } from './components/templatePreview.js';
import { slotPreview } from './components/slotPreview.js';
import { slotHistory } from './components/slotHistory.js';
import { mrqlEditor } from './components/mrqlEditor.js';
import { mrqlBar } from './components/mrqlBar.js';
import { mrqlChart } from './components/mrqlChart.js';
import { groupTree } from './components/groupTree.js';
import { pluginSettings } from './components/pluginSettings.js';
import { pluginScheduleRun } from './components/pluginScheduleRun.js';
import { pluginGitAction } from './components/pluginGitAction.js';
import { pluginActionModal } from './components/pluginActionModal.js';
import { setupPluginAgent } from './components/pluginAgent.js';
import { massEditModal } from './components/massEdit.js';
import { cardActionMenu } from './components/cardActionMenu.js';
import { mentionTextarea } from './components/mentionTextarea.js';
import { adminExport } from './components/adminExport.js';
import { savedQueryRunner, syncQueryParams } from './components/savedQueryRunner.js';
import { schemaConflictStatus } from './components/schemaConflictStatus.js';
import { mobileNav } from './components/mobileNav.js';
import { pluginNavFilter } from './components/pluginNavFilter.js';
import { adminImport } from './components/adminImport.js';
import { adminOverview } from './components/adminOverview.js';
import { aiSettings } from './components/aiSettings.js';
import { settingsPage, settingRow } from './components/adminSettingsPage.js';
import timeline from './components/timeline.js';
import calendarDate from './components/calendarDate.js';
import { savedSearches } from './components/savedSearches.js';
import { schemaEditorModal } from './components/schemaEditorModal.ts';
import { formGuide } from './components/formGuide.js';
import { formLayout } from './components/formLayout.js';
import { schemaMetaFields } from './components/schemaMetaFields.js';
import { schemaSearchFields } from './components/schemaSearchFields.js';
import { sectionConfigForm } from './components/sectionConfigForm.js';
import { templateBundle } from './components/templateBundle.js';
import { templateEditorNav } from './components/templateEditorNav.js';
import { templateSlotCluster, templateSlotGroups } from './components/templateSlotCluster.js';
import { templateRevisions } from './components/templateRevisions.js';
import { accountSecurity } from './components/accountSecurity.js';
import { resourceUpload } from './components/resourceUpload.js';
import { setupDownloadListRefresh } from './components/downloadListRefresh.js';
import { reductionBulkAction } from './components/resourceReductionBulk.js';
import { reductionCreateForm } from './components/resourceReductionCreate.js';
import { reductionLibraryStart, reductionCardAction, reductionBackLink } from './components/reductionStart.js';
import { registerReductionReviewStore } from './components/reductionReview.js';
import { reductionSettingsForm } from './components/reductionSettings.js';

// Import utility modules
import { renderMentions } from './utils/renderMentions.js';
import { createLiveRegion } from './utils/ariaLiveRegion.js';

// Import web components
import './webcomponents/expandabletext.js';
import './webcomponents/inlineedit.js';
import './webcomponents/meta-shortcode.ts';
import './webcomponents/deferredShortcodes.js';
import './webcomponents/tabsShortcode.js';
import './webcomponents/reloadShortcode.js';
import './webcomponents/autorefreshShortcode.js';
import './webcomponents/calendarShortcode.js';
import './webcomponents/mrqlPager.js';
import './webcomponents/actionShortcode.js';
import './schema-editor/schema-editor.ts';

// Expose utility functions globally for templates that use them
window.abortableFetch = abortableFetch;
window.isUndef = isUndef;
window.isNumeric = isNumeric;
window.pick = pick;
window.setCheckBox = setCheckBox;
window.updateClipboard = updateClipboard;
window.parseQueryParams = parseQueryParams;
window.addMetaToGroup = addMetaToGroup;
window.addMetaToResource = addMetaToResource;
window.renderJsonTable = renderJsonTable;
window.renderResultSetTable = renderResultSetTable;
window.errorMessageFromResponse = errorMessageFromResponse;
window.generateParamNameForMeta = generateParamNameForMeta;
window.renderMentions = renderMentions;
window.getJSONValue = getJSONValue;
// The query page's run form refreshes queryParams from its inputs on every input event.
window.syncQueryParams = syncQueryParams;
window.getJSONOrObjValue = getJSONOrObjValue;
// Lets a shared form field declare a `parameters` callback over sibling controls.
window.selectorFormParameters = selectorFormParameters;

// Global, lazily-created ARIA live regions for one-off status announcements
// (inline-edit saves, inline description saves, etc.). Exposed on window so
// both bundled modules and inline template handlers can announce.
let _politeLiveRegion = null;
let _assertiveLiveRegion = null;
window.mahAnnounce = (message, { assertive = false } = {}) => {
  if (!message) return;
  if (assertive) {
    if (!_assertiveLiveRegion) _assertiveLiveRegion = createLiveRegion(document.body, { assertive: true });
    _assertiveLiveRegion.announce(message);
  } else {
    if (!_politeLiveRegion) _politeLiveRegion = createLiveRegion(document.body);
    _politeLiveRegion.announce(message);
  }
};

// Register Alpine plugins (must be done before Alpine.start())
Alpine.plugin(morph);
Alpine.plugin(collapse);
Alpine.plugin(focus);

// Register Alpine stores
registerBulkSelectionStore(Alpine);
registerSavedSettingStore(Alpine);
registerLightboxStore(Alpine);
registerTemplateEditorStore(Alpine);
guardTemplateEditor(Alpine);
registerEntityPickerStore(Alpine);
registerPasteUploadStore(Alpine);
registerConfirmDialogStore(Alpine);
registerGenerationDisclosureStore(Alpine);
// The compare banner reads the image comparator's pixel-diff percentage
// through this store: the banner is outside that component's Alpine scope.
registerComparePixelDiffStore(Alpine);
// The reduction review is a store because its state crosses the body/sidebar
// split: the Clusters live in the body and the apply controls in the sidebar,
// which are two Alpine roots.
registerReductionReviewStore(Alpine);

// Register Alpine data components
Alpine.data('singleEntitySelector', singleEntitySelector);
Alpine.data('creatableEntitySelector', creatableEntitySelector);
Alpine.data('dynamicEntitySelector', dynamicEntitySelector);
Alpine.data('multiEntitySelector', multiEntitySelector);
Alpine.data('tagFieldSelector', tagFieldSelector);
Alpine.data('tagEditorSelector', tagEditorSelector);
Alpine.data('confirmAction', confirmAction);
Alpine.data('descriptionEditor', descriptionEditor);
Alpine.data('confirmGroupDelete', confirmGroupDelete);
Alpine.data('freeFields', freeFields);
Alpine.data('bulkSelectionForms', bulkSelectionForms);
Alpine.data('selectableItem', selectableItem);
Alpine.data('globalSearch', globalSearch);
Alpine.data('mobileNav', mobileNav);
Alpine.data('pluginNavFilter', pluginNavFilter);
Alpine.data('multiSort', multiSort);
Alpine.data('jobCenter', jobCenter);
Alpine.data('jobPanel', jobPanel);
Alpine.data('assistantPanel', assistantPanel);
Alpine.data('assistantCard', assistantCard);
Alpine.data('assistantSave', assistantSave);
Alpine.data('assistantChart', assistantChart);
Alpine.data('assistantTable', assistantTable);
Alpine.data('jobList', jobList);
Alpine.data('jobBulkCommands', jobBulkCommands);
Alpine.data('jobFilterTimes', jobFilterTimes);
Alpine.data('jobSummary', jobSummary);
Alpine.data('jobDismissAll', jobDismissAll);
Alpine.data('compareView', compareView);
Alpine.data('versionCompareSelection', versionCompareSelection);
Alpine.data('groupCompareView', groupCompareView);
Alpine.data('imageCropper', imageCropper);
Alpine.data('videoTrimmer', videoTrimmer);
Alpine.data('customThumbnail', customThumbnail);
Alpine.data('imageActions', imageActions);
Alpine.data('textDiff', textDiff);
Alpine.data('blockEditor', blockEditor);
Alpine.data('blockText', blockText);
Alpine.data('blockHeading', blockHeading);
Alpine.data('blockDivider', blockDivider);
Alpine.data('blockTodos', blockTodos);
Alpine.data('blockGallery', blockGallery);
Alpine.data('blockReferences', blockReferences);
Alpine.data('blockTable', blockTable);
Alpine.data('blockSpreadsheet', blockSpreadsheet);
Alpine.data('blockCalendar', blockCalendar);
Alpine.data('eventModal', eventModal);
Alpine.data('blockPlugin', blockPlugin);
Alpine.data('blockApp', blockApp);
// Signing out removes every locally kept block draft (templates/logout.tpl, which loads
// no bundle, does the same through public/clearBlockDrafts.js).
installLogoutDraftClear();
Alpine.data('sharedTodos', sharedTodos);
Alpine.data('sharedCalendar', sharedCalendar);
Alpine.data('codeEditor', codeEditor);
Alpine.data('markdownEditor', markdownEditor);
Alpine.data('templateGeneration', templateGeneration);
Alpine.data('templatePreviewContext', templatePreviewContext);
Alpine.data('slotPreview', slotPreview);
Alpine.data('slotHistory', slotHistory);
Alpine.data('mrqlEditor', mrqlEditor);
Alpine.data('mrqlBar', mrqlBar);
Alpine.data('mrqlChart', mrqlChart);
Alpine.data('groupTree', groupTree);
Alpine.data('pluginSettings', pluginSettings);
Alpine.data('pluginScheduleRun', pluginScheduleRun);
Alpine.data('pluginGitAction', pluginGitAction);
Alpine.data('pluginActionModal', pluginActionModal);
Alpine.data('massEditModal', massEditModal);
Alpine.data('cardActionMenu', cardActionMenu);
Alpine.data('mentionTextarea', mentionTextarea);
Alpine.data('adminExport', adminExport);
Alpine.data('savedQueryRunner', savedQueryRunner);
Alpine.data('adminImport', adminImport);
Alpine.data('adminOverview', adminOverview);
Alpine.data('aiSettings', aiSettings);
Alpine.data('settingsPage', settingsPage);
Alpine.data('settingRow', settingRow);
Alpine.data('timeline', timeline);
Alpine.data('calendarDate', calendarDate);
Alpine.data('savedSearches', savedSearches);
Alpine.data('schemaEditorModal', schemaEditorModal);
Alpine.data('schemaMetaFields', schemaMetaFields);
Alpine.data('schemaConflictStatus', schemaConflictStatus);
Alpine.data('formGuide', formGuide);
Alpine.data('formLayout', formLayout);
Alpine.data('schemaSearchFields', schemaSearchFields);
Alpine.data('sectionConfigForm', sectionConfigForm);
Alpine.data('templateBundle', templateBundle);
Alpine.data('templateEditorNav', templateEditorNav);
Alpine.data('templateSlotCluster', templateSlotCluster);
Alpine.data('templateSlotGroups', templateSlotGroups);
Alpine.data('templateRevisions', templateRevisions);
Alpine.data('accountSecurity', accountSecurity);
Alpine.data('resourceUpload', resourceUpload);
Alpine.data('reductionBulkAction', reductionBulkAction);
Alpine.data('reductionCreateForm', reductionCreateForm);
Alpine.data('reductionSettingsForm', reductionSettingsForm);
Alpine.data('reductionLibraryStart', reductionLibraryStart);
Alpine.data('reductionBackLink', reductionBackLink);
Alpine.data('reductionCardAction', reductionCardAction);
Alpine.data('bulkAction', bulkAction);

// Expose Alpine globally for debugging and morph usage
window.Alpine = Alpine;
window.mahSelectors = { mountSingle: mountSingleEntitySelector };
initMahMetaEditorsSDK();

// Keep every category stylesheet in the head once it arrives, before Alpine renders anything
// that could carry or replace one.
startCustomCSSHoist();
startAdjacentLabels();

// Start Alpine
Alpine.start();

// The compare page's image comparison (ADR 0012): imported as its own chunk, only
// where the compare partial's placeholder is on the page
loadImageCompare(document, undefined, (label, pair) => writeComparePixelDiffLabel(Alpine, label, pair));

// Spreadsheet blocks on a share page (ADR 0013): read-only grids, imported only where one is shown.
// On the note page each block mounts its own grid (blockSpreadsheet).
void mountSharedSpreadsheets(document);

// Initialize lightbox on DOM ready
document.addEventListener('DOMContentLoaded', () => {
  Alpine.store('lightbox').init();
  Alpine.store('lightbox').initFromDOM();
});

// AI requests of plugins: window.mahAgent and the forms that carry data-mah-agent
setupPluginAgent();

// Setup bulk selection listeners
setupBulkSelectionListeners();

// Setup global paste listener (handles file-input paste, modal, and context detection)
setupPasteListener();
setupDropListener();

// Setup entity-link hover-preview cards (respects the "showHoverPreviews" setting)
setupHoverCard();

// Refresh resource lists when background downloads complete. The coordinator owns
// burst coalescing and serialization; main supplies the Alpine reconciliation that
// must run after a successful morph.
setupDownloadListRefresh({
  afterRefresh: () => Alpine.store('lightbox').initFromDOM(),
});
